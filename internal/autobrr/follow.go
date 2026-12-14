package autobrr

import (
	"context"
	"errors"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/s0up4200/blabbrr/internal/bouncer"
)

var errDisconnected = errors.New("autobrr connection interrupted")

func (c *client) follow(ctx context.Context, feed *bouncer.Feed) error {
	commands := make(chan command)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(commands)
		limit := rate.NewLimiter(4, 128)
		for {
			if c.conn.SetReadDeadline(time.Now().Add(3*pingInterval)) != nil {
				return
			}
			cmd, err := c.read()
			if err != nil || !limit.Allow() {
				return
			}
			select {
			case commands <- cmd:
			case <-done:
				return
			}
		}
	}()
	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	check := time.NewTicker(grantInterval)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-feed.Done():
			return feed.Err()
		case <-check.C:
			if err := feed.Check(ctx); err != nil {
				return err
			}
		case <-ping.C:
			if err := c.send("PING :blabbrr"); err != nil {
				return err
			}
		case line := <-feed.Messages():
			if err := c.deliver(ctx, feed, line); err != nil {
				return err
			}
		case cmd, ok := <-commands:
			if !ok {
				return errDisconnected
			}
			switch cmd.name {
			case "QUIT", "PART":
				return nil
			case "PONG":
				continue
			case "PING":
				if err := c.send("PONG :" + cmd.arg); err != nil {
					return err
				}
			case "JOIN":
				if err := c.join(ctx, feed, cmd.arg); err != nil {
					return err
				}
			default:
				if err := c.send(":blabbrr 481 " + c.nick + " :This connection is read only"); err != nil {
					return err
				}
			}
		}
	}
}

func (c *client) join(ctx context.Context, feed *bouncer.Feed, channels string) error {
	if strings.Contains(channels, " ") {
		return c.send(":blabbrr 475 " + c.nick + " * :Configure keys on blabbrr")
	}
	for name := range strings.SplitSeq(channels, ",") {
		if err := feed.Join(ctx, name); err != nil {
			if !errors.Is(err, bouncer.ErrRefused) {
				return err
			}
			if err := c.send(":blabbrr 403 " + c.nick + " * :Channel unavailable"); err != nil {
				return err
			}
			continue
		}
		if err := feed.Check(ctx); err != nil {
			return err
		}
		if err := c.send(
			":"+c.nick+"!user@blabbrr JOIN "+name,
			":blabbrr 353 "+c.nick+" = "+name+" :"+c.nick,
			":blabbrr 366 "+c.nick+" "+name+" :End of NAMES",
		); err != nil {
			return err
		}
	}
	return nil
}

func (c *client) deliver(ctx context.Context, feed *bouncer.Feed, line bouncer.Announcement) error {
	deadline := line.Received.Add(bouncer.MaxAnnounceDelay)
	var batch [32]string
	count := 0
	for {
		if !validNick(line.Nick) {
			return errFrame
		}
		if at := line.Received.Add(bouncer.MaxAnnounceDelay); at.Before(deadline) {
			deadline = at
		}
		batch[count] = ":" + line.Nick + "!b@b PRIVMSG " + line.Target + " :" + line.Text
		count++
		if count == len(batch) || len(feed.Messages()) == 0 {
			break
		}
		line = <-feed.Messages()
	}
	check, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	if err := feed.Check(check); err != nil {
		return err
	}
	return c.write(deadline, batch[:count])
}
