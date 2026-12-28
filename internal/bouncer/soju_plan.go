package bouncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/s0up4200/blabbrr/internal/domain"
	"github.com/s0up4200/blabbrr/internal/history"
	"github.com/s0up4200/blabbrr/internal/ircconn"
)

// MovePlan is what a move off soju would start from. It never holds a password or a key.
type MovePlan struct {
	Network  domain.NetworkID `json:"network"`
	Name     string           `json:"name"`
	Address  string           `json:"address"`
	TLS      bool             `json:"tls"`
	Nick     string           `json:"nick"`
	Username string           `json:"username"`
	Realname string           `json:"realname"`
	// Login says how soju signs in: "password", "certificate" or "none". It is empty if soju did not say.
	Login    string        `json:"login,omitzero"`
	Account  string        `json:"account,omitzero"`
	Paused   bool          `json:"paused"`
	History  SojuHistory   `json:"history,omitzero"`
	Complete bool          `json:"complete"`
	Channels []PlannedRoom `json:"channels"`
}

type PlannedRoom struct {
	SojuRoom
	InviteOnly bool `json:"inviteOnly"`
	// Key is "known" if soju shares the key, "unknown" if the person has to enter it and "none" for a channel without one.
	Key string `json:"key"`
	// Checked is false if soju could not tell how people get into this channel.
	Checked bool `json:"checked"`
}

func (b *Bouncer) PlanMove(ctx context.Context, id domain.NetworkID) (MovePlan, error) {
	running, err := b.running(id)
	if err != nil {
		return MovePlan{}, err
	}
	config := b.configOf(running)
	username, name, soju := sojuBinding(config)
	if !soju {
		return MovePlan{}, fmt.Errorf("%w: this network does not connect through soju", ErrInvalid)
	}
	listed, err := listSoju(ctx, SojuLogin{pins: strings.Join(config.Pins, " "), Address: config.Address, TLS: config.TLS, Username: username, Password: config.Secrets.AccountPassword}, "")
	if err != nil {
		return MovePlan{}, err
	}
	at := slices.IndexFunc(listed, func(n ircconn.BouncerNetwork) bool { return strings.EqualFold(n.Name, name) })
	if at < 0 {
		return MovePlan{}, fmt.Errorf("%w: soju has no network named %s anymore", ErrInvalid, name)
	}
	plan := planFor(listed[at], id, config.Name)
	if plan.History, err = b.sojuHistory(ctx, id); err != nil {
		return MovePlan{}, err
	}
	saved, err := b.reader.SavedChannels(ctx, id)
	if err != nil {
		return MovePlan{}, err
	}
	if err := plan.askSoju(ctx, b.sojuLogin(running, sojuMoveClient), saved); err != nil {
		return MovePlan{}, unreachableSoju(err)
	}
	return plan, nil
}

func planFor(upstream ircconn.BouncerNetwork, id domain.NetworkID, name string) MovePlan {
	return MovePlan{
		Network: id, Name: name, Address: directAddress(upstream), TLS: upstream.TLS, Nick: upstream.Nick, Username: upstream.Username, Realname: upstream.Realname,
		Channels: []PlannedRoom{},
	}
}

// askSoju adds what soju says about the network. If soju stops answering, the plan keeps what it said until then and stays incomplete.
func (plan *MovePlan) askSoju(ctx context.Context, login ircconn.HistoryLogin, saved []history.SavedChannel) error {
	control, err := ircconn.OpenSojuControl(ctx, login)
	if err != nil {
		return err
	}
	defer control.Close()
	if !control.KeepsHistory() {
		plan.History = SojuHistoryMemory
	}
	link, err := control.Link(ctx)
	if err != nil {
		return err
	}
	plan.Paused = link.Paused
	if plan.Login, plan.Account, err = control.SASL(ctx); err != nil {
		return err
	}
	found := control.Channels(ctx)
	var joined []string
	for _, room := range found.Rooms {
		if room.State == "joined" {
			joined = append(joined, room.Name)
		}
	}
	modes, err := control.Modes(ctx, joined)
	for _, room := range moveRooms(found, saved) {
		plan.Channels = append(plan.Channels, plannedRoom(room, modes))
	}
	plan.Complete = found.Complete && err == nil
	return err
}

func plannedRoom(room SojuRoom, modes []ircconn.ChannelModes) PlannedRoom {
	planned := PlannedRoom{SojuRoom: room, Key: "none"}
	// Without a connection soju calls every channel that it would join disconnected.
	planned.Join = room.Join || room.State == "disconnected" && !room.Detached && !room.Hidden
	at := slices.IndexFunc(modes, func(mode ircconn.ChannelModes) bool { return domain.Fold(mode.Name) == domain.Fold(room.Name) })
	if at < 0 {
		return planned
	}
	planned.Checked, planned.InviteOnly = true, modes[at].InviteOnly
	switch {
	case modes[at].Key != "":
		planned.Key = "known"
	case modes[at].Keyed:
		planned.Key = "unknown"
	}
	return planned
}

func unreachableSoju(err error) error {
	switch {
	case errors.Is(err, ircconn.ErrLoginRefused):
		return fmt.Errorf("%w: soju did not accept the saved username and password", ErrInvalid)
	case errors.Is(err, context.Canceled):
		return err
	}
	return fmt.Errorf("%w: soju did not answer. Check that it is running and try again", ErrInvalid)
}
