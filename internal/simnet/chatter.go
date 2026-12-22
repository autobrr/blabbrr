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

type Talk struct {
	Channel string
	Nick    string
	Text    string
}

type speaker struct {
	nick    string
	bridged bool
}

type conversation struct {
	channel  string
	waiting  [][]line
	unsaid   []line
	speakers [speakersPerTalk]speaker
	lastNick string
	lastText string
}

type Corpus struct {
	random   *rand.Rand
	released string
	lounge   conversation
	help     conversation
}

func NewCorpus(seed uint64) *Corpus {
	corpus := &Corpus{random: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
	corpus.released = corpus.release(pick(corpus.random, projects))
	corpus.lounge = conversation{channel: LoungeChannel, waiting: slices.Clone(loungeTalks)}
	corpus.help = conversation{channel: HelpChannel, waiting: slices.Clone(helpTalks)}
	for _, talks := range [][][]line{corpus.lounge.waiting, corpus.help.waiting} {
		corpus.random.Shuffle(len(talks), func(i, j int) { talks[i], talks[j] = talks[j], talks[i] })
	}
	return corpus
}

func (c *Corpus) Regulars() []string { return regulars }

func (c *Corpus) release(project string) string {
	return fmt.Sprintf("%s %d.%d.%d", project, 1+c.random.IntN(4), c.random.IntN(20), c.random.IntN(10))
}

func (c *Corpus) Next(mention string) Talk {
	roll := c.random.IntN(100)
	project := pick(c.random, projects)
	switch {
	case roll < 5:
		link := "https://projects.test/" + strings.ToLower(project)
		return Talk{Channel: AnnounceChannel, Nick: AnnounceBot, Text: "\x0309,12Help wanted: \x0313,12'" + project + "' \x0309,12- \x0300,12" + link + " \x0309,12- \x0300,12" + pick(c.random, wanted)}
	case roll < 25:
		c.released = c.release(project)
		link := "https://releases.test/" + strings.ToLower(strings.ReplaceAll(c.released, " ", "/"))
		return Talk{Channel: AnnounceChannel, Nick: AnnounceBot, Text: "\x02\x0307New release:\x0f \x0309" + c.released + "\x03 \x0314-\x03 Changes: \x0305" + pick(c.random, changes) + "\x03 \x0314-\x03 \x0312" + link + "\x03"}
	case roll < 40:
		return c.chat(&c.help, mention)
	default:
		return c.chat(&c.lounge, mention)
	}
}

func (c *Corpus) chat(talk *conversation, mention string) Talk {
	opening := len(talk.unsaid) == 0
	if opening {
		c.open(talk, mention)
	}
	by, text := talk.speakers[talk.unsaid[0].speaker], strings.ReplaceAll(talk.unsaid[0].text, releaseMark, c.released)
	talk.unsaid = talk.unsaid[1:]
	switch reply := c.random.IntN(1000); {
	case opening:
	case reply < 360, by.bridged && reply < 620:
		text = talk.lastNick + ": " + text
	case !by.bridged && reply < 440 && !strings.Contains(talk.lastText, `"`):
		quote := talk.lastText
		if len(quote) > 40 {
			quote, _, _ = strings.CutLast(quote[:41], " ")
			quote += "..."
		}
		text = talk.lastNick + `: re "` + quote + `" - ` + text
	}
	talk.lastNick, talk.lastText = by.nick, text
	if by.bridged {
		return Talk{Channel: talk.channel, Nick: BridgeBot, Text: "[" + by.nick + "] " + text}
	}
	return Talk{Channel: talk.channel, Nick: by.nick, Text: text}
}

func (c *Corpus) open(talk *conversation, mention string) {
	aside := mention != "" && c.random.IntN(80) == 0
	taken := []string{talk.lastNick}
	for index := range talk.speakers {
		by := speaker{bridged: talk.channel == LoungeChannel && !aside && c.random.IntN(4) == 0}
		crowd := regulars
		if by.bridged {
			crowd = siteUsers
		}
		for by.nick = pick(c.random, crowd); slices.Contains(taken, by.nick); {
			by.nick = pick(c.random, crowd)
		}
		talk.speakers[index] = by
		taken = append(taken, by.nick)
	}
	if aside {
		talk.unsaid = []line{{text: mention + ": " + pick(c.random, asides)}}
		return
	}
	talk.unsaid = talk.waiting[0]
	half := len(talk.waiting) / 2
	talk.waiting = slices.Insert(talk.waiting[1:], half+c.random.IntN(half), talk.unsaid)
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
