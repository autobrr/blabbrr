package simnet

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	LoungeChannel   = "#lounge"
	HelpChannel     = "#help"
	AnnounceChannel = "#announce"
	AnnounceBot     = "Announcer"
	InviteBot       = "Gatekeeper"
	BridgeBot       = "SiteBridge"
)

var siteUsers = []string{"moonfrog", "lowtide", "pixel_pete", "nebula9", "quietkite", "brine"}

var regulars = []string{
	"zeph", "orbitmoth", "CopperComet", "bitowl", "reedfox", "pebblepop", "quillbeam", "puff", "tinwhale",
	"hexdust", "glintfin", "cloudcat", "starling_7", "mistpixel", "dockermoth", "mossbyte", "frostfin",
	"little_lark", "duskdot", "frozenfern", "fizzwing", "softspark", "riverbit", "tea_otter", "pixelpond",
	"mothlight", "sunloaf", "driftkit", "tidepool", "nightjar", "oakbyte", "inkfin",
}

var openers = []string{
	"anyone else seeing slow announces today?",
	"does the new filter support regex in the release name field?",
	"my ratio finally crossed 2.0, only took a year",
	"is cross-seed worth setting up for a small library?",
	"qbittorrent keeps stalling at 99.9%% on one torrent",
	"what do you all use for hardlinks across two pools?",
	"freeleech starts tonight, clear some disk space",
	"just moved everything to docker, wish me luck",
	"the 2160p remux of that is 78 GB, worth it?",
	"how long do you seed before you delete?",
	"my vpn port changed again and everything shows 0 peers",
	"is there a way to mute the announce bot without leaving?",
	"sonarr grabbed the wrong release group again",
	"upgraded to 10gbit and now the disks are the bottleneck",
	"which client handles 20k torrents best these days?",
	"got a hit and run warning for something I seeded 3 days",
	"anyone tried the new season pack feature?",
	"recheck after a move takes forever on spinning disks",
	"what is the invite command for the staff channel again?",
	"reverse proxy keeps dropping the websocket after a minute",
}

var answers = []string{
	"yes, since the last release",
	"no, you need the dev build for that",
	"same here, started about an hour ago",
	"check the logs, it usually says why",
	"hardlinks only work inside one filesystem, use reflinks or one pool",
	"works for me, did you restart after changing it?",
	"that is a known bug, there is an issue open",
	"try a recheck and then a force reannounce",
	"I seed forever, disks are cheap",
	"set the category first, then the save path follows",
	"it is in the wiki under automation",
	"turn off the port forward check and it goes away",
	"lol classic",
	"thanks, that fixed it",
	"did not know that, nice",
	"depends on the tracker rules, read the hnr page",
	"qbittorrent with a tuned libtorrent 2 handles that fine",
	"I would wait for the proper, the first cap had sync issues",
}

var titles = []string{
	"The.Long.Way.Home", "Quiet.Harbor", "Northern.Lights", "Paper.Moons", "Iron.Orchard", "Second.Summer",
	"Glass.Rivers", "The.Last.Cartographer", "Midnight.Ferry", "Static.Bloom", "Copper.Skies", "Hollow.Crown.Road",
}

var formats = []string{
	"1080p.WEB-DL.DDP5.1.H.264", "2160p.WEB-DL.DV.HDR.DDP5.1.Atmos.H.265", "1080p.BluRay.x264", "2160p.UHD.BluRay.REMUX.HDR.TrueHD.7.1",
	"720p.HDTV.x264", "1080p.AMZN.WEB-DL.DDP2.0.H.264",
}

var groups = []string{"NTb", "FLUX", "CMRG", "SiC", "playWEB", "EDITH", "KiNGS", "TEPES"}

type Talk struct {
	Channel string
	Nick    string
	Text    string
}

type Corpus struct {
	random   *rand.Rand
	lastNick map[string]string
	lastText map[string]string
}

func NewCorpus(seed uint64) *Corpus {
	return &Corpus{
		random:   rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)),
		lastNick: make(map[string]string),
		lastText: make(map[string]string),
	}
}

func (c *Corpus) Regulars() []string { return regulars }

func (c *Corpus) Release() string {
	return fmt.Sprintf("%s.%d.%s-%s", pick(c.random, titles), 1990+c.random.IntN(37), pick(c.random, formats), pick(c.random, groups))
}

func (c *Corpus) Next(mention string) Talk {
	roll := c.random.IntN(100)
	if roll < 5 {
		link := "https://tracker.test/requests/" + strconv.Itoa(30000+c.random.IntN(9000))
		return Talk{Channel: AnnounceChannel, Nick: AnnounceBot, Text: "\x0309,12New Request: \x0313,12'" + c.Release() + "' \x0309,12- \x0300,12" + link + " \x0309,12- \x0300,12adventure action fantasy"}
	}
	if roll < 25 {
		size := fmt.Sprintf("%.1f GB", 1+c.random.Float64()*60)
		link := "https://tracker.test/t/" + strconv.Itoa(100000+c.random.IntN(900000))
		return Talk{Channel: AnnounceChannel, Nick: AnnounceBot, Text: "\x02\x0307New Torrent:\x0f \x0309" + c.Release() + "\x03 \x0314-\x03 Size: \x0305" + size + "\x03 \x0314-\x03 \x0312" + link + "\x03"}
	}
	channel := LoungeChannel
	if roll < 40 {
		channel = HelpChannel
	}
	nick := pick(c.random, regulars)
	for nick == c.lastNick[channel] {
		nick = pick(c.random, regulars)
	}
	text := strings.ReplaceAll(pick(c.random, openers), "%%", "%")
	if channel == LoungeChannel && c.random.IntN(4) == 0 {
		nick = pick(c.random, siteUsers)
		if previous := c.lastNick[channel]; previous != "" && c.random.IntN(2) == 0 {
			text = previous + ": " + pick(c.random, answers)
		}
		c.lastNick[channel], c.lastText[channel] = nick, text
		return Talk{Channel: channel, Nick: BridgeBot, Text: "[" + nick + "] " + text}
	}
	previous, previousText := c.lastNick[channel], c.lastText[channel]
	switch reply := c.random.IntN(1000); {
	case mention != "" && reply < 3:
		text = mention + ": " + strings.ToLower(text[:1]) + text[1:]
	case previous != "" && reply < 300:
		text = previous + ": " + pick(c.random, answers)
	case previous != "" && previousText != "" && reply < 360:
		quote, _, _ := strings.Cut(previousText, `"`)
		if len(quote) > 40 {
			quote = strings.TrimRight(quote[:40], " ") + "..."
		}
		text = previous + `: re "` + quote + `" - ` + pick(c.random, answers)
	case reply < 440:
		text = "has anyone grabbed " + c.Release() + " yet?"
	}
	c.lastNick[channel], c.lastText[channel] = nick, text
	return Talk{Channel: channel, Nick: nick, Text: text}
}

func (c *Corpus) Answer() string { return pick(c.random, answers) }

func pick[T any](random *rand.Rand, items []T) T {
	return items[random.IntN(len(items))]
}

type demoRole struct{ channel, change, nick string }

var demoRoles = []demoRole{
	{LoungeChannel, "+q", "CopperComet"},
	{LoungeChannel, "+o", "zeph"},
	{LoungeChannel, "+o", "orbitmoth"},
	{LoungeChannel, "+h", "reedfox"},
	{LoungeChannel, "+v", "bitowl"},
	{LoungeChannel, "+v", "pebblepop"},
	{LoungeChannel, "+v", "frostfin"},
	{HelpChannel, "+o", "zeph"},
	{AnnounceChannel, "+v", AnnounceBot},
}

const lurkerCount = 600

var (
	lurkerMoods   = []string{"quiet", "sleepy", "brave", "lazy", "cosmic", "rusty", "silver", "tiny", "grumpy", "lucky", "mellow", "nimble", "pixel", "retro", "salty", "witty"}
	lurkerAnimals = []string{"otter", "falcon", "badger", "panda", "lynx", "gecko", "heron", "koala", "moose", "raven", "shrimp", "tapir", "walrus", "yak", "zebra", "bison"}
)

func SeatLurkers(server *Server, channelName string) {
	for index := range lurkerCount {
		nick := lurkerMoods[index%len(lurkerMoods)] + "_" + lurkerAnimals[index/len(lurkerMoods)%len(lurkerAnimals)]
		if round := index / (len(lurkerMoods) * len(lurkerAnimals)); round > 0 {
			nick += strconv.Itoa(round)
		}
		server.Join(nick, channelName)
	}
}

type ChatterOptions struct {
	UserNick  string
	HoldNick  time.Duration
	TalkEvery time.Duration
	Still     bool
}

func RunChatter(ctx context.Context, server *Server, options ChatterOptions) {
	corpus := NewCorpus(uint64(time.Now().UnixNano()))
	for _, nick := range regulars {
		server.SignIn(nick, strings.ToLower(nick))
		server.Join(nick, LoungeChannel)
		if corpus.random.IntN(3) == 0 {
			server.Join(nick, HelpChannel)
		}
	}
	server.Join(AnnounceBot, AnnounceChannel)
	server.Join(BridgeBot, LoungeChannel)
	for _, role := range demoRoles {
		server.Mode("ChanServ", role.channel, role.change, role.nick)
	}
	if options.Still {
		<-ctx.Done()
		return
	}

	replies := make(chan Heard, 64)
	server.OnHeard(func(heard Heard) {
		if heard.Command == "NOTICE" {
			return
		}
		select {
		case replies <- heard:
		default:
		}
	})
	if options.HoldNick > 0 {
		server.Join(options.UserNick, LoungeChannel)
		release := time.AfterFunc(options.HoldNick, func() { server.Quit(options.UserNick, "Ping timeout: 240 seconds") })
		defer release.Stop()
	}

	talk := time.NewTicker(max(options.TalkEvery, 50*time.Millisecond))
	defer talk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-talk.C:
			next := corpus.Next(options.UserNick)
			server.Join(next.Nick, next.Channel)
			server.Say(next.Nick, next.Channel, next.Text)
			if corpus.random.IntN(25) == 0 {
				churn(server, corpus)
			}
		case heard := <-replies:
			respond(ctx, server, corpus, heard)
		}
	}
}

var visitors = slices.DeleteFunc(slices.Clone(regulars), func(nick string) bool {
	return slices.ContainsFunc(demoRoles, func(role demoRole) bool {
		return role.channel == LoungeChannel && role.nick == nick
	})
})

func churn(server *Server, corpus *Corpus) {
	nick := pick(corpus.random, visitors)
	if corpus.random.IntN(2) == 0 {
		server.Part(nick, LoungeChannel, "")
		return
	}
	server.Join(nick, LoungeChannel)
}

func respond(ctx context.Context, server *Server, corpus *Corpus, heard Heard) {
	responder := pick(corpus.random, regulars)
	target := heard.Target
	if !strings.HasPrefix(target, "#") {
		responder, target = heard.Target, heard.From
	} else if addressed, _, found := strings.Cut(heard.Text, ":"); found && isRegular(addressed) {
		responder = addressed
	}
	text := corpus.Answer()
	if strings.HasPrefix(target, "#") {
		text = heard.From + ": " + text
	}
	delay := 900*time.Millisecond + time.Duration(corpus.random.IntN(1800))*time.Millisecond
	timer := time.AfterFunc(delay, func() {
		if strings.HasPrefix(target, "#") {
			server.Join(responder, target)
		}
		server.Say(responder, target, text)
	})
	context.AfterFunc(ctx, func() { timer.Stop() })
}

func isRegular(nick string) bool {
	for _, regular := range regulars {
		if strings.EqualFold(regular, nick) {
			return true
		}
	}
	return false
}
