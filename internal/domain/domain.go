package domain

import (
	"cmp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type (
	NetworkID int64
	BufferID  int64
	MessageID int64
	UnixMilli int64
)

type BufferKind string

const (
	BufferServer  BufferKind = "server"
	BufferChannel BufferKind = "channel"
	BufferQuery   BufferKind = "query"
)

const ServerBufferName = "*"

type MessageKind string

const (
	KindMessage MessageKind = "message"
	KindAction  MessageKind = "action"
	KindNotice  MessageKind = "notice"
	KindJoin    MessageKind = "join"
	KindPart    MessageKind = "part"
	KindQuit    MessageKind = "quit"
	KindKick    MessageKind = "kick"
	KindNick    MessageKind = "nick"
	KindTopic   MessageKind = "topic"
	KindMode    MessageKind = "mode"
	KindError   MessageKind = "error"
)

// Command returns the IRC command a line of this kind arrives as.
func (k MessageKind) Command() string {
	switch k {
	case KindMessage, KindAction:
		return "PRIVMSG"
	case KindNotice, KindError:
		return "NOTICE"
	case KindJoin:
		return "JOIN"
	case KindPart:
		return "PART"
	case KindQuit:
		return "QUIT"
	case KindKick:
		return "KICK"
	case KindNick:
		return "NICK"
	case KindTopic:
		return "TOPIC"
	case KindMode:
		return "MODE"
	}
	return ""
}

func (k MessageKind) Conversational() bool {
	switch k {
	case KindMessage, KindAction, KindNotice:
		return true
	case KindJoin, KindPart, KindQuit, KindKick, KindNick, KindTopic, KindMode, KindError:
		return false
	}
	return false
}

type ReplyCertainty string

const (
	ReplyExplicit  ReplyCertainty = "explicit"
	ReplyTagged    ReplyCertainty = "tagged"
	ReplyQuoted    ReplyCertainty = "quoted"
	ReplyAddressed ReplyCertainty = "addressed"
)

type Reply struct {
	Unavailable bool           `json:"unavailable,omitzero"`
	To          MessageID      `json:"to"`
	Nick        string         `json:"nick"`
	Snippet     string         `json:"snippet"`
	Certainty   ReplyCertainty `json:"certainty"`
	Body        string         `json:"body,omitempty"`
}

type Message struct {
	ID          MessageID   `json:"id"`
	Buffer      BufferID    `json:"buffer"`
	Time        UnixMilli   `json:"ts"`
	Kind        MessageKind `json:"kind"`
	Nick        string      `json:"nick"`
	Text        string      `json:"text"`
	Self        bool        `json:"self,omitzero"`
	Highlight   bool        `json:"highlight,omitzero"`
	Bookmarked  bool        `json:"bookmarked,omitzero"`
	ClientTag   string      `json:"clientTag,omitempty"`
	Reply       *Reply      `json:"reply,omitempty"`
	Style       []Span      `json:"style,omitempty"`
	Role        Role        `json:"role,omitempty"`
	Via         string      `json:"via,omitempty"`
	MsgID       string      `json:"-"`
	Unconfirmed bool        `json:"-"`
	Echoed      LateEcho    `json:"-"`
	Origin      Origin      `json:"-"`

	AudienceUnknown bool `json:"audienceUnknown,omitzero"`
}

// LateEcho is the server's answer to a message that was already saved: the time
// it gave the message and the newest message here when the answer arrived.
type LateEcho struct {
	At    UnixMilli
	After MessageID
}

// Origin is the IRC framing of a stored line. The chat view does not show
// it, but a downstream IRC client needs it to replay the line faithfully.
type Origin struct {
	// User is the user@host part of the sender's prefix.
	User    string
	Account string
	// Command is the IRC command the line arrived as. Reads fill in the
	// command the kind implies when the line was stored without one.
	Command string
	// ReplyTo is the msgid named by the +draft/reply tag.
	ReplyTo string
	// Lead is the text a relay bot put before the speech that Relayed cut
	// off, such as "<alice> ".
	Lead string
	// Aside is where a line went when it is kept somewhere else, as
	// "nick: text" in the server buffer or "@#chan: text" in the channel.
	// Only the live event and the channel history of IRC clients have it.
	Aside string
	// Realname is the real name an extended-join JOIN came with. Only the
	// live event has it.
	Realname string
}

// Prefix returns the sender as nick!user@host, or the bare nick or server
// name when the user@host part is unknown.
func (o Origin) Prefix(nick string) string {
	if o.User == "" || nick == "" {
		return nick
	}
	return nick + "!" + o.User
}

func (m Message) Relayed(speaker string, cut int) Message {
	if speaker == "" || cut <= 0 || cut >= len(m.Text) {
		return m
	}
	m.Via, m.Nick, m.Origin.Lead, m.Text = m.Nick, speaker, m.Text[:cut], m.Text[cut:]
	m.Style = trimSpans(m.Style, cut)
	m.Role = ""
	return m
}

func trimSpans(spans []Span, cut int) []Span {
	if len(spans) == 0 {
		return spans
	}
	kept := make([]Span, 0, len(spans))
	for _, span := range spans {
		switch {
		case cut >= len(span.Text):
			cut -= len(span.Text)
		case cut > 0:
			span.Text = span.Text[cut:]
			cut = 0
			kept = append(kept, span)
		default:
			kept = append(kept, span)
		}
	}
	return kept
}

type Role string

const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleOp     Role = "op"
	RoleHalfop Role = "halfop"
	RoleVoice  Role = "voice"
)

type Member struct {
	Nick    string `json:"nick"`
	Role    Role   `json:"role,omitempty"`
	Host    string `json:"host,omitempty"`
	Account string `json:"account,omitempty"`
	// User is the user name before the @ in the member's prefix, for
	// downstream IRC clients.
	User string `json:"-"`
	// Prefix holds the symbols of every rank the member holds, highest
	// first, such as "@+", for downstream IRC clients.
	Prefix string `json:"-"`
	// Realname is the real name the network gave for the member, or "" when
	// it gave none, for downstream IRC clients.
	Realname string `json:"-"`
}

// PersonChangeKind says what a network reported about someone.
type PersonChangeKind string

const (
	// PersonAccount is a sign-in to an account, or a sign-out.
	PersonAccount PersonChangeKind = "ACCOUNT"
	// PersonAway is going away or coming back.
	PersonAway PersonChangeKind = "AWAY"
	// PersonHost is a new user name and host.
	PersonHost PersonChangeKind = "CHGHOST"
)

// PersonChange is what a network reports about someone in a joined channel
// between their lines: the account they use, whether they are away, or where
// they connect from. No history keeps it.
type PersonChange struct {
	Kind PersonChangeKind
	Nick string
	// User is the user@host part of their prefix as the change arrived, so
	// from before a host change.
	User string
	Time UnixMilli
	// Account is the account they signed in to, or "" once signed out.
	Account string
	// Away is their away message, or "" once they are back.
	Away string
	// Ident and Host are the user name and host a host change gave them.
	Ident string
	Host  string
	// Channels names the joined channels they are in.
	Channels []string
	// Self is set when the change is about the person's own connection.
	Self bool
}

type Span struct {
	Text      string `json:"text"`
	Fg        string `json:"fg,omitempty"`
	Bg        string `json:"bg,omitempty"`
	Bold      bool   `json:"bold,omitzero"`
	Italic    bool   `json:"italic,omitzero"`
	Underline bool   `json:"underline,omitzero"`
	Strike    bool   `json:"strike,omitzero"`
	Mono      bool   `json:"mono,omitzero"`
	Reverse   bool   `json:"reverse,omitzero"`
}

type Buffer struct {
	ExpiredThrough MessageID     `json:"expiredThrough,omitzero"`
	HistoryVersion int64         `json:"historyVersion,omitzero"`
	HistoryAdded   int64         `json:"historyAdded,omitzero"`
	ID             BufferID      `json:"id"`
	Network        NetworkID     `json:"network"`
	Name           string        `json:"name"`
	Kind           BufferKind    `json:"kind"`
	Muted          bool          `json:"muted,omitzero"`
	MutedUntil     UnixMilli     `json:"mutedUntil,omitzero"`
	Pinned         bool          `json:"pinned,omitzero"`
	Position       int           `json:"position,omitzero"`
	Closed         bool          `json:"closed,omitzero"`
	ReadVersion    int64         `json:"readVersion,omitzero"`
	StateVersion   int64         `json:"stateVersion,omitzero"`
	MentionsUpTo   MessageID     `json:"mentionsUpTo,omitzero"`
	ReadMentions   []MessageID   `json:"readMentions,omitempty"`
	ReadUpTo       MessageID     `json:"readUpTo"`
	Newest         MessageID     `json:"newest"`
	NewestAt       UnixMilli     `json:"newestAt,omitzero"`
	Unread         int           `json:"unread"`
	Mentions       int           `json:"mentions"`
	Topic          Topic         `json:"topic,omitzero"`
	Previews       PreviewChoice `json:"previews,omitzero"`

	MentionsExcluded bool      `json:"mentionsExcluded"`
	MentionsVersion  int64     `json:"mentionsVersion,omitzero"`
	MentionsThrough  MessageID `json:"-"`
	RemovedThrough   MessageID `json:"removedThrough,omitzero"`
}

func (b Buffer) MayAlert(line Message) bool {
	return line.Origin.Command == "INVITE" || !b.MentionsExcluded && line.ID > b.MentionsThrough
}

type Topic struct {
	Text  string    `json:"text"`
	Style []Span    `json:"style,omitempty"`
	By    string    `json:"by,omitempty"`
	At    UnixMilli `json:"at,omitzero"`
}

type NetworkPhase string

const (
	PhaseConnecting     NetworkPhase = "connecting"
	PhaseAuthenticating NetworkPhase = "authenticating"
	PhaseJoining        NetworkPhase = "joining"
	PhaseReady          NetworkPhase = "ready"
	PhaseWaiting        NetworkPhase = "waiting"
	PhaseStopped        NetworkPhase = "stopped"
)

func (p NetworkPhase) CanSend() bool {
	switch p {
	case PhaseReady, PhaseJoining:
		return true
	case PhaseConnecting, PhaseAuthenticating, PhaseWaiting, PhaseStopped:
		return false
	}
	return false
}

type NetworkStatus struct {
	Untrusted  string       `json:"untrusted,omitempty"`
	ID         NetworkID    `json:"id"`
	Name       string       `json:"name"`
	Phase      NetworkPhase `json:"phase"`
	Connection string       `json:"connection,omitempty"`
	Operator   bool         `json:"operator,omitzero"`
	Nick       string       `json:"nick"`
	Detail     string       `json:"detail,omitempty"`
	Muted      bool         `json:"muted,omitzero"`
	Ignored    []string     `json:"ignored,omitempty"`
	Icon       string       `json:"icon,omitempty"`
	IconTone   string       `json:"iconTone,omitempty"`
	Revision   uint64       `json:"revision"`
}

type ReadChange struct {
	Mentions     []MessageID `json:"mentions,omitempty"`
	MentionsUpTo MessageID   `json:"mentionsUpTo,omitzero"`
	UpTo         MessageID   `json:"upTo,omitzero"`
	From         MessageID   `json:"from,omitzero"`
	ReadVersion  *int64      `json:"readVersion,omitzero"`
}

type ReadState struct {
	ReadVersion  int64       `json:"readVersion,omitzero"`
	Buffer       BufferID    `json:"buffer"`
	MentionsUpTo MessageID   `json:"mentionsUpTo,omitzero"`
	ReadMentions []MessageID `json:"readMentions,omitempty"`
	ReadUpTo     MessageID   `json:"readUpTo"`
	Unread       int         `json:"unread"`
	Mentions     int         `json:"mentions"`
}

type Event interface{ event() }

type MessageAppended struct{ Message Message }

// ActivityUnlogged is a join, part, quit, nick, mode, topic or kick line that
// the logging settings kept out of history. Its Message has no ID. Only
// live IRC clients follow it, so they keep up with the channels.
type ActivityUnlogged struct{ Message Message }

type BufferChanged struct {
	Buffer Buffer
	Order  *ConversationsOrdered
}

type ReadChanged struct{ State ReadState }

type NetworkChanged struct{ Status NetworkStatus }

type NetworkRemoved struct{ ID NetworkID }

// BufferRemoved means a conversation and its history were deleted for good.
type BufferRemoved struct {
	ID      BufferID
	Network NetworkID
}

type BuffersOrdered struct {
	Buffers []BufferID `json:"buffers"`
	Pinned  bool       `json:"pinned"`
}

type NetworksOrdered struct{ Networks []NetworkID }

type SojuState string

const (
	SojuWaiting     SojuState = "waiting"
	SojuFetching    SojuState = "fetching"
	SojuAdding      SojuState = "adding"
	SojuDone        SojuState = "done"
	SojuFailed      SojuState = "failed"
	SojuUnavailable SojuState = "unavailable"
)

type SojuJob struct {
	Network      NetworkID `json:"network"`
	State        SojuState `json:"state"`
	Reason       string    `json:"reason,omitzero"`
	Chats        int       `json:"chats"`
	ChatsFetched int       `json:"chatsFetched"`
	Fetched      int64     `json:"fetched"`
	Added        int64     `json:"added"`
	Present      int64     `json:"present"`
	Partial      bool      `json:"partial,omitzero"`
	Listed       bool      `json:"-"`
	OnlyOffline  bool      `json:"-"`
}

func (j SojuJob) Active() bool {
	return j.State == SojuWaiting || j.State == SojuFetching || j.State == SojuAdding
}

type SojuJobChanged struct{ Job SojuJob }
type ConversationsOrdered struct {
	Pinned   []BufferID          `json:"pinned"`
	Channels []BufferID          `json:"channels"`
	Direct   []BufferID          `json:"direct"`
	States   []ConversationState `json:"states,omitempty"`
}

type ConversationState struct {
	ID           BufferID `json:"id"`
	StateVersion int64    `json:"stateVersion"`
}

type ConversationList string

const (
	ListPinned   ConversationList = "pinned"
	ListChannels ConversationList = "channels"
	ListDirect   ConversationList = "direct"
)

type ConversationView string

const (
	ViewMixed    ConversationView = "mixed"
	ViewChannels ConversationView = "channels"
	ViewDirect   ConversationView = "direct"
	ViewNetwork  ConversationView = "network"
)

type ViewEdge string

const (
	EdgeStart ViewEdge = "start"
	EdgeEnd   ViewEdge = "end"
)

type ConversationMove struct {
	From    ConversationList `json:"from"`
	To      ConversationList `json:"to"`
	View    ConversationView `json:"view"`
	Network NetworkID        `json:"network,omitzero"`
	Visible []BufferID       `json:"visible,omitempty"`
	Before  BufferID         `json:"before,omitzero"`
	After   BufferID         `json:"after,omitzero"`
	Edge    ViewEdge         `json:"edge,omitempty"`
	Restore bool             `json:"restore,omitzero"`
}

func (l ConversationList) known() bool {
	return l == ListPinned || l == ListChannels || l == ListDirect
}

func (m ConversationMove) ChangesPin() bool {
	return m.From.known() && m.To.known() && (m.From == ListPinned) != (m.To == ListPinned)
}

func (m ConversationMove) Valid() bool {
	targets := 0
	for _, given := range []bool{m.Before != 0, m.After != 0, m.Edge != ""} {
		if given {
			targets++
		}
	}
	if m.Restore {
		return m.ChangesPin() && targets == 0 && m.View == "" && m.Network == 0 && m.Visible == nil
	}
	if targets != 1 || (m.From != m.To && !m.ChangesPin()) || (m.View == ViewNetwork) != (m.Network != 0) {
		return false
	}
	if m.Edge != "" && m.Edge != EdgeStart && m.Edge != EdgeEnd {
		return false
	}
	switch m.To {
	case ListPinned:
		return m.View == ViewMixed || m.View == ViewChannels || m.View == ViewDirect || m.View == ViewNetwork
	case ListChannels:
		return m.View == ViewNetwork
	case ListDirect:
		return m.View == ViewDirect || m.View == ViewNetwork
	}
	return false
}

func (m ConversationMove) Shows(network NetworkID, kind BufferKind) bool {
	switch m.View {
	case ViewMixed:
		return true
	case ViewChannels:
		return kind == BufferChannel
	case ViewDirect:
		return kind == BufferQuery
	case ViewNetwork:
		return network == m.Network
	}
	return false
}

type ConversationReset struct {
	List    ConversationList `json:"list"`
	Network NetworkID        `json:"network,omitzero"`
}

func (r ConversationReset) Valid() bool {
	return r.List == ListDirect && r.Network == 0 || r.List == ListChannels && r.Network > 0
}

type ChatState struct {
	ID             BufferID  `json:"id"`
	Newest         MessageID `json:"newest"`
	HistoryVersion int64     `json:"historyVersion"`
	ReadUpTo       MessageID `json:"readUpTo"`
	ReadVersion    int64     `json:"readVersion"`
	Unread         int       `json:"unread"`
	Mentions       int       `json:"mentions"`
	Pinned         bool      `json:"pinned"`
	StateVersion   int64     `json:"stateVersion"`
}

func (b Buffer) ChatState() ChatState {
	return ChatState{
		ID: b.ID, Newest: b.Newest, HistoryVersion: b.HistoryVersion, ReadUpTo: b.ReadUpTo, ReadVersion: b.ReadVersion,
		Unread: b.Unread, Mentions: b.Mentions, Pinned: b.Pinned, StateVersion: b.StateVersion,
	}
}

type CloseOutcome string

const (
	CloseDone    CloseOutcome = "closed"
	CloseChanged CloseOutcome = "changed"
	CloseInvalid CloseOutcome = "invalid"
	CloseFailed  CloseOutcome = "failed"
)

type ChatClosed struct {
	ID      BufferID     `json:"id"`
	Outcome CloseOutcome `json:"outcome"`
}

type SojuMoveState string

const (
	MoveWaiting    SojuMoveState = "waiting"
	MoveChecking   SojuMoveState = "checking"
	MovePausing    SojuMoveState = "pausing"
	MoveFetching   SojuMoveState = "fetching"
	MoveConnecting SojuMoveState = "connecting"
	MoveReturning  SojuMoveState = "returning"
	MoveMoved      SojuMoveState = "moved"
	MoveFailed     SojuMoveState = "failed"
)

func (s SojuMoveState) Active() bool { return s != MoveMoved && s != MoveFailed }

// Holds reports whether soju may be paused, so that nothing can be sent.
func (s SojuMoveState) Holds() bool {
	return s == MovePausing || s == MoveFetching || s == MoveConnecting || s == MoveReturning
}

type MoveNeed string

const (
	NeedsInvite MoveNeed = "invite"
	NeedsKey    MoveNeed = "key"
)

type MoveRoom struct {
	Name   string   `json:"name"`
	Reason string   `json:"reason,omitzero"`
	Needs  MoveNeed `json:"needs,omitzero"`
}

type SojuMove struct {
	Network       NetworkID     `json:"network"`
	State         SojuMoveState `json:"state"`
	Reason        string        `json:"reason,omitzero"`
	Untrusted     string        `json:"untrusted,omitzero"`
	Paused        bool          `json:"paused,omitzero"`
	RefusedResume bool          `json:"refusedResume,omitzero"`
	// Fetched counts the messages that the present step has read from soju.
	Fetched  int        `json:"fetched,omitzero"`
	Channels []MoveRoom `json:"channels"`
}

type SojuMoveChanged struct{ Move SojuMove }

type NickChange struct {
	Added   string  `json:"added,omitempty"`
	Removed string  `json:"removed,omitempty"`
	Member  *Member `json:"member,omitempty"`
}

type MembersChanged struct {
	Buffer BufferID `json:"buffer"`
	NickChange
}

// PersonChanged is an account, away or host change of someone on a network.
// Only live IRC clients follow it.
type PersonChanged struct {
	Network NetworkID
	Change  PersonChange
}

type MessagesRevised struct {
	Buffer   BufferID
	Messages []Message
}

type UploadDestinationsChanged struct{}

type PreferencesChanged struct{ Preferences Preferences }

type StatusMode string

const (
	StatusGrouped StatusMode = "grouped"
	StatusEach    StatusMode = "each"
	StatusHidden  StatusMode = "hidden"
	StatusMargin  StatusMode = "margin"
)

type NetworkClick string

const (
	NetworkClickMessages NetworkClick = "messages"
	NetworkClickFold     NetworkClick = "fold"
)

type UnreadBadges string

const (
	BadgesAll      UnreadBadges = "all"
	BadgesMentions UnreadBadges = "mentions"
)

type AlertTiming string

const (
	AlertWhenAway AlertTiming = "away"
	AlertAlways   AlertTiming = "always"
)

type GIFPlayback string

const (
	GIFAutomatic  GIFPlayback = "automatic"
	GIFHoverOrTap GIFPlayback = "hover-or-tap"
)

type ImageMode string

const (
	ImageOptimized  ImageMode = "optimized"
	ImageResolution ImageMode = "resolution"
)

type ImageFormat string

const (
	ImageWebP ImageFormat = "webp"
	ImageJPEG ImageFormat = "jpeg"
	ImagePNG  ImageFormat = "png"
)

type Appearance struct {
	Theme      string            `json:"theme,omitzero"`
	Mode       string            `json:"mode,omitzero"`
	Font       string            `json:"font,omitzero"`
	Size       string            `json:"size,omitzero"`
	Variations map[string]string `json:"variations,omitempty"`
}

type AppearanceWrite struct {
	UserID  string     `json:"userId"`
	Choices Appearance `json:"choices"`
}

type Preferences struct {
	ImageMode         ImageMode    `json:"imageMode"`
	ImageFormat       ImageFormat  `json:"imageFormat"`
	ImageQuality      int          `json:"imageQuality"`
	ImageEdge         int          `json:"imageEdge"`
	DoNotDisturbUntil UnixMilli    `json:"doNotDisturbUntil,omitzero"`
	Revision          int64        `json:"revision"`
	StatusMessages    StatusMode   `json:"statusMessages"`
	NetworkClick      NetworkClick `json:"networkClick"`
	NetworkIcons      bool         `json:"networkIcons"`
	UnreadBadges      UnreadBadges `json:"unreadBadges"`
	GatherMuted       bool         `json:"gatherMuted"`
	Emoticons         bool         `json:"emoticons"`
	EmojiTone         int          `json:"emojiTone"`
	LinkPreviews      bool         `json:"linkPreviews"`
	GIFPlayback       GIFPlayback  `json:"gifPlayback"`
	AlertTiming       AlertTiming  `json:"alertTiming"`
	NeverPreview      []string     `json:"neverPreview"`
	Appearance        *Appearance  `json:"appearance,omitzero"`
}

func (p Preferences) Quiet(now UnixMilli) bool {
	return p.DoNotDisturbUntil == -1 || p.DoNotDisturbUntil > now
}

type PreferencesChange struct {
	ImageMode         *ImageMode    `json:"imageMode,omitzero"`
	ImageFormat       *ImageFormat  `json:"imageFormat,omitzero"`
	ImageQuality      *int          `json:"imageQuality,omitzero"`
	ImageEdge         *int          `json:"imageEdge,omitzero"`
	DoNotDisturbUntil *UnixMilli    `json:"doNotDisturbUntil,omitzero"`
	StatusMessages    *StatusMode   `json:"statusMessages,omitzero"`
	NetworkClick      *NetworkClick `json:"networkClick,omitzero"`
	NetworkIcons      *bool         `json:"networkIcons,omitzero"`
	UnreadBadges      *UnreadBadges `json:"unreadBadges,omitzero"`
	GatherMuted       *bool         `json:"gatherMuted,omitzero"`
	Emoticons         *bool         `json:"emoticons,omitzero"`
	EmojiTone         *int          `json:"emojiTone,omitzero"`
	LinkPreviews      *bool         `json:"linkPreviews,omitzero"`
	GIFPlayback       *GIFPlayback  `json:"gifPlayback,omitzero"`
	AlertTiming       *AlertTiming  `json:"alertTiming,omitzero"`
	NeverPreview      *[]string     `json:"neverPreview,omitzero"`

	ShareAppearance  *AppearanceWrite `json:"shareAppearance,omitzero"`
	ChangeAppearance *AppearanceWrite `json:"changeAppearance,omitzero"`
}

type PreviewChoice string

const (
	PreviewsUsual PreviewChoice = ""
	PreviewsOn    PreviewChoice = "on"
	PreviewsOff   PreviewChoice = "off"
)

func (c PreviewChoice) Valid() bool {
	return c == PreviewsUsual || c == PreviewsOn || c == PreviewsOff
}

func QuietByName(name string) bool {
	return strings.Contains(Fold(name), "announce")
}

func PreviewsShown(preferences Preferences, buffer Buffer) bool {
	switch buffer.Previews {
	case PreviewsOn:
		return buffer.Kind != BufferServer
	case PreviewsOff:
		return false
	case PreviewsUsual:
	}
	return preferences.LinkPreviews && buffer.Kind != BufferServer && !QuietByName(buffer.Name)
}

func (MessageAppended) event()           {}
func (ActivityUnlogged) event()          {}
func (BufferChanged) event()             {}
func (ReadChanged) event()               {}
func (NetworkChanged) event()            {}
func (NetworkRemoved) event()            {}
func (BufferRemoved) event()             {}
func (BuffersOrdered) event()            {}
func (SojuJobChanged) event()            {}
func (SojuMoveChanged) event()           {}
func (NetworksOrdered) event()           {}
func (ConversationsOrdered) event()      {}
func (MembersChanged) event()            {}
func (PersonChanged) event()             {}
func (MessagesRevised) event()           {}
func (UploadDestinationsChanged) event() {}
func (PreferencesChanged) event()        {}

var rfc1459Fold = strings.NewReplacer("[", "{", "]", "}", `\`, "|", "~", "^")

func Fold(name string) string {
	return rfc1459Fold.Replace(strings.ToLower(name))
}

func IsChannelName(target string) bool {
	return target != "" && strings.ContainsRune("#&!+", rune(target[0]))
}

func CleanNetworkName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 64 || strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }) {
		return "", false
	}
	return name, true
}

type ChannelConfig struct {
	Name  string `json:"name"`
	Muted bool   `json:"muted,omitzero"`
}

type ConnectPlan struct {
	Enabled      bool         `json:"enabled"`
	SaveOperator bool         `json:"saveOperator"`
	Revision     string       `json:"revision"`
	Rows         []ConnectRow `json:"rows"`
}

type ConnectRow struct {
	ID       string `json:"id"`
	Template string `json:"template,omitempty"`
}

func (row ConnectRow) SecretName() string { return "row/" + row.ID }

type NetworkConfig struct {
	Pins           []string        `json:"pins,omitempty"`
	OnConnect      ConnectPlan     `json:"onConnect,omitzero"`
	Username       string          `json:"username,omitempty"`
	Realname       string          `json:"realname,omitempty"`
	FromSoju       string          `json:"fromSoju,omitempty"`
	Name           string          `json:"name"`
	Address        string          `json:"address"`
	TLS            bool            `json:"tls"`
	Nick           string          `json:"nick"`
	Account        string          `json:"account,omitempty"`
	Upstream       string          `json:"upstream,omitempty"`
	Website        string          `json:"website,omitempty"`
	Channels       []ChannelConfig `json:"channels"`
	Ignored        []string        `json:"ignored,omitempty"`
	Invites        []InviteCommand `json:"invites,omitempty"`
	LastInviteID   uint64          `json:"lastInviteID,omitzero"`
	InviteRevision string          `json:"inviteRevision,omitzero"`
	Disabled       bool            `json:"disabled,omitzero"`
	AutoAway       *AutoAway       `json:"autoAway,omitempty"`
	Secrets        NetworkSecrets  `json:"-"`
}

const (
	DefaultAutoAwayMessage = "Auto away"
	DefaultAutoAwayDelay   = time.Minute
	MaxAutoAwayDelay       = 24 * time.Hour
	MaxAwayLength          = 300
)

// AutoAway marks the account away on a network once no client has been
// attached to it for the delay. A network without its own setting follows
// the account default.
type AutoAway struct {
	Enabled bool   `json:"enabled"`
	Message string `json:"message,omitempty"`
	// Delay is the grace period in seconds after the last client detaches.
	// Zero means DefaultAutoAwayDelay.
	Delay int `json:"delay,omitzero"`
}

func (a AutoAway) Text() string {
	return cmp.Or(strings.TrimSpace(a.Message), DefaultAutoAwayMessage)
}

func (a AutoAway) Wait() time.Duration {
	if a.Delay <= 0 {
		return DefaultAutoAwayDelay
	}
	return time.Duration(a.Delay) * time.Second
}

func (a AutoAway) Valid() bool {
	return len(a.Message) <= MaxAwayLength && !strings.ContainsAny(a.Message, "\r\n\x00") &&
		a.Delay >= 0 && time.Duration(a.Delay)*time.Second <= MaxAutoAwayDelay
}

type SiteIcon struct {
	Site      string
	Hash      string
	Tone      string
	FetchedAt UnixMilli
	Failures  int
	RetryAt   UnixMilli
}

type Network struct {
	ID       NetworkID
	Config   NetworkConfig
	Muted    bool
	Position int
}

const NoLocalPassword = "!"

type Account struct {
	Username     string
	PasswordHash string
	Stamp        string
}

func (a Account) HasPassword() bool {
	return a.PasswordHash != "" && a.PasswordHash != NoLocalPassword
}

type SignInMethod string

const (
	Password SignInMethod = "password"
	OIDC     SignInMethod = "oidc"
)

type SignInIdentity struct {
	Issuer        string
	Subject       string
	VerifiedEmail string
}

type SignInSession struct {
	HasPassword  bool
	Identity     SignInIdentity
	Method       SignInMethod
	Stamp        string
	Expires      UnixMilli
	Username     string
	AccountStamp string
}

type PushKeys struct {
	Private string
	Public  string
}

type PushDevice struct {
	SessionID string
	Endpoint  string
	P256dh    string
	Auth      string
}
