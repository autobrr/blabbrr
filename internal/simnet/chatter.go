package simnet

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/s0up4200/blabbrr/internal/domain"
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

type talk struct {
	speakers [speakersPerTalk]speaker
	lines    []line
}

type room struct {
	channel  string
	waiting  []talk
	open     talk
	last     speaker
	lastText string
}

type Corpus struct {
	random   *rand.Rand
	released string
	lounge   room
	help     room
	asides   []talk
	seconds  []talk
}

func NewCorpus(seed uint64) *Corpus {
	corpus := &Corpus{random: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
	corpus.released = corpus.release(pick(corpus.random, projects))
	corpus.lounge = room{channel: LoungeChannel, waiting: cast(loungeTalks, 4)}
	corpus.help = room{channel: HelpChannel, waiting: cast(helpTalks, 0)}
	corpus.asides = cast(addressed(asides), 0)
	corpus.seconds = cast(addressed(seconds), 0)
	for _, talks := range [][]talk{corpus.lounge.waiting, corpus.help.waiting, corpus.asides, corpus.seconds} {
		corpus.random.Shuffle(len(talks), func(i, j int) { talks[i], talks[j] = talks[j], talks[i] })
	}
	return corpus
}

func addressed(texts []string) [][]line {
	script := make([][]line, len(texts))
	for index, text := range texts {
		script[index] = []line{{text: mentionMark + ": " + text}}
	}
	return script
}

func cast(script [][]line, bridgedOneIn int) []talk {
	random := rand.New(rand.NewPCG(uint64(bridgedOneIn), 0x9e3779b97f4a7c15))
	talks := make([]talk, len(script))
	for index, lines := range script {
		talks[index].lines = lines
		var taken []string
		for seat := range talks[index].speakers {
			by, crowd := speaker{bridged: bridgedOneIn > 0 && random.IntN(bridgedOneIn) == 0}, regulars
			if by.bridged {
				crowd = siteUsers
			}
			for by.nick = pick(random, crowd); slices.Contains(taken, by.nick); {
				by.nick = pick(random, crowd)
			}
			talks[index].speakers[seat] = by
			taken = append(taken, by.nick)
		}
	}
	return talks
}

func (c *Corpus) Regulars() []string { return regulars }

func (c *Corpus) release(project string) string {
	return fmt.Sprintf("%s %d.%d.%d", project, 1+c.random.IntN(4), c.random.IntN(20), c.random.IntN(10))
}

func (c *Corpus) Next(mention string) Talk {
	roll := c.random.IntN(100)
	if roll < 25 {
		return c.Announcement()
	}
	in := &c.lounge
	if roll < 40 {
		in = &c.help
	}
	opening := len(in.open.lines) == 0
	if opening {
		waiting := &in.waiting
		if mention != "" && c.random.IntN(80) == 0 {
			waiting = &c.asides
		}
		in.open = take(waiting, in.last.nick)
	}
	return c.say(in, mention, opening)
}

func (c *Corpus) Announcement() Talk {
	project := pick(c.random, projects)
	if c.random.IntN(5) == 0 {
		link := "https://projects.test/" + strings.ToLower(project)
		return Talk{Channel: AnnounceChannel, Nick: AnnounceBot, Text: "\x0309,12Help wanted: \x0313,12'" + project + "' \x0309,12- \x0300,12" + link + " \x0309,12- \x0300,12" + pick(c.random, wanted)}
	}
	c.released = c.release(project)
	link := "https://releases.test/" + strings.ToLower(strings.ReplaceAll(c.released, " ", "/"))
	return Talk{Channel: AnnounceChannel, Nick: AnnounceBot, Text: "\x02\x0307New release:\x0f \x0309" + c.released + "\x03 \x0314-\x03 Changes: \x0305" + pick(c.random, changes) + "\x03 \x0314-\x03 \x0312" + link + "\x03"}
}

func (c *Corpus) Backlog(mention string) [][]Talk {
	lounge, help, aside := len(c.lounge.waiting)*3/4, len(c.help.waiting)*3/4, len(c.asides)*3/4
	if mention == "" {
		aside = 0
	}
	conversations := make([][]Talk, 0, lounge+help+aside)
	for lounge+help+aside > 0 {
		in, waiting, left := &c.lounge, &c.lounge.waiting, &lounge
		switch roll := c.random.IntN(lounge + help + aside); {
		case roll < aside:
			waiting, left = &c.asides, &aside
		case roll < aside+help:
			in, waiting, left = &c.help, &c.help.waiting, &help
		}
		*left--
		in.open = take(waiting, in.last.nick)
		conversation := []Talk{c.Announcement(), c.say(in, mention, true)}
		for len(in.open.lines) > 0 {
			conversation = append(conversation, c.say(in, mention, false))
		}
		conversations = append(conversations, conversation)
	}
	return conversations
}

func take(waiting *[]talk, avoid string) talk {
	index := max(0, slices.IndexFunc(*waiting, func(next talk) bool { return next.speakers[0].nick != avoid }))
	next := (*waiting)[index]
	*waiting = append(slices.Delete(*waiting, index, index+1), next)
	return next
}

func (c *Corpus) say(in *room, mention string, opening bool) Talk {
	next := in.open.lines[0]
	in.open.lines = in.open.lines[1:]
	by, text := in.open.speakers[next.speaker], strings.NewReplacer(releaseMark, c.released, mentionMark, mention).Replace(next.text)
	switch reply := c.random.IntN(1000); {
	case opening:
	case reply < 360, by.bridged && reply < 620:
		text = in.last.nick + ": " + text
	case !by.bridged && !in.last.bridged && reply < 440 && !strings.Contains(in.lastText, `"`):
		quote := in.lastText
		if len(quote) > 40 {
			quote, _, _ = strings.CutLast(quote[:41], " ")
			quote += "..."
		}
		text = in.last.nick + `: re "` + quote + `" - ` + text
	}
	in.last, in.lastText = by, text
	if by.bridged {
		return Talk{Channel: in.channel, Nick: BridgeBot, Text: "[" + by.nick + "] " + text}
	}
	return Talk{Channel: in.channel, Nick: by.nick, Text: text}
}

func (c *Corpus) Answer() (nick, text string) {
	index := c.random.IntN(len(answers))
	return regulars[index], answers[index]
}

func (c *Corpus) Second(mention, first string) (nick, text string) {
	next := take(&c.seconds, first)
	return next.speakers[0].nick, strings.ReplaceAll(next.lines[0].text, mentionMark, mention)
}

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

func RunChatter(ctx context.Context, server *Server, corpus *Corpus, options ChatterOptions) {
	for _, nick := range regulars {
		server.SignIn(nick, strings.ToLower(nick))
		server.Join(nick, LoungeChannel)
		helps := slices.ContainsFunc(demoRoles, func(role demoRole) bool { return role.channel == HelpChannel && role.nick == nick })
		if helps || corpus.random.IntN(3) == 0 {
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

	answering := newReplier(corpus, func(nick, target, text string) {
		if strings.HasPrefix(target, "#") {
			server.Join(nick, target)
		}
		server.Say(nick, target, text)
	})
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
			answering.hear(ctx, heard)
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

type replier struct {
	corpus *Corpus
	say    func(nick, target, text string)
	second map[string]*time.Timer
}

func newReplier(corpus *Corpus, say func(nick, target, text string)) *replier {
	return &replier{corpus: corpus, say: say, second: make(map[string]*time.Timer)}
}

func (r *replier) hear(ctx context.Context, heard Heard) {
	first, text := r.corpus.Answer()
	soon := r.between(900*time.Millisecond, 2700*time.Millisecond)
	if !strings.HasPrefix(heard.Target, "#") {
		r.sayAfter(ctx, soon, heard.Target, heard.From, text)
		return
	}
	if addressed, _, found := strings.Cut(heard.Text, ":"); found {
		if index := slices.IndexFunc(regulars, func(nick string) bool { return strings.EqualFold(nick, addressed) }); index >= 0 {
			first = regulars[index]
		}
	}
	r.sayAfter(ctx, soon, first, heard.Target, heard.From+": "+text)
	person := domain.Fold(heard.From)
	if waiting := r.second[person]; waiting != nil {
		waiting.Stop()
	}
	nick, text := r.corpus.Second(heard.From, first)
	r.second[person] = r.sayAfter(ctx, r.between(15*time.Second, 25*time.Second), nick, heard.Target, text)
}

func (r *replier) between(from, to time.Duration) time.Duration {
	return from + time.Duration(r.corpus.random.Int64N(int64(to-from)))
}

func (r *replier) sayAfter(ctx context.Context, delay time.Duration, nick, target, text string) *time.Timer {
	return time.AfterFunc(delay, func() {
		if ctx.Err() == nil {
			r.say(nick, target, text)
		}
	})
}
