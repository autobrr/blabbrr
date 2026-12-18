package ircserver

import (
	"github.com/ergochat/irc-go/ircmsg"

	"github.com/s0up4200/blabbrr/internal/guard"
)

// response gathers what one client command answers. When the client sent
// the command with a label and asked for labeled-response, the answer goes
// out labeled: one line carries the label, several share a
// labeled-response batch and no line at all becomes ACK. The first line
// waits until the command is done or a second line comes. From the second
// line on the batch is open and each line goes out as it comes, so a long
// answer such as LIST holds no more than one line back. Otherwise every
// line goes out at once.
type response struct {
	c     *client
	label string

	mu guard.Mutex
	// first is the line held back while it may be the only one.
	first *ircmsg.Message
	// ref names the labeled-response batch once it is open.
	ref  string
	done bool
}

// respond starts the answer to a command from the client.
func (c *client) respond(command ircmsg.Message) *response {
	out := &response{c: c}
	if present, label := command.GetTag("label"); present && label != "" && c.has("labeled-response") && c.has("batch") {
		out.label = label
	}
	return out
}

// direct is an answer that goes out line by line, for what no client
// command asked.
func (c *client) direct() *response {
	return &response{c: c}
}

func (r *response) labeled() bool { return r.label != "" }

func (r *response) send(message ircmsg.Message) {
	if r.label == "" {
		r.c.send(message)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		r.c.send(message)
		return
	}
	r.add(message)
}

// within adds a line to a labeled answer still under way and drops it once
// the answer is done. Without a label it sends the line at once.
func (r *response) within(message ircmsg.Message) {
	if r.label == "" {
		r.c.send(message)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.done {
		r.add(message)
	}
}

// add puts a line in a labeled answer under way. The caller holds mu.
func (r *response) add(message ircmsg.Message) {
	switch {
	case r.ref != "":
		r.c.send(inBatch(message, r.ref))
	case r.first == nil:
		r.first = &message
	default:
		r.ref = r.c.batchRef()
		r.c.sendLabeled(r.withLabel(ircmsg.MakeMessage(nil, serverName, "BATCH", "+"+r.ref, "labeled-response")))
		r.c.send(inBatch(*r.first, r.ref))
		r.first = nil
		r.c.send(inBatch(message, r.ref))
	}
}

func (r *response) withLabel(line ircmsg.Message) ircmsg.Message {
	tags := line.AllTags()
	if tags == nil {
		tags = make(map[string]string, 1)
	}
	tags["label"] = r.label
	return ircmsg.MakeMessage(tags, line.Source, line.Command, line.Params...)
}

// reply sends a numeric or other server reply addressed to the client.
func (r *response) reply(command string, params ...string) {
	r.send(ircmsg.MakeMessage(nil, serverName, command, append([]string{r.c.currentNick()}, params...)...))
}

// notice sends a NOTICE from blabbrr.
func (r *response) notice(text string) {
	r.send(ircmsg.MakeMessage(nil, serverName, "NOTICE", r.c.currentNick(), text))
}

// standard sends a standard reply: FAIL, WARN or NOTE, the command it is
// about, a code, any context and a description.
func (r *response) standard(kind, command, code string, context ...string) {
	r.send(ircmsg.MakeMessage(nil, serverName, kind, append([]string{command, code}, context...)...))
}

// fail sends FAIL with a description as the last of context.
func (r *response) fail(command, code string, context ...string) {
	r.standard("FAIL", command, code, context...)
}

// batch sends lines as one batch of a type when the client takes batches,
// or line by line otherwise. Lines that already belong to a batch stay in
// it, which then nests in the new one.
func (r *response) batch(kind string, params []string, lines []ircmsg.Message) {
	if !r.c.has("batch") {
		for _, line := range lines {
			r.send(line)
		}
		return
	}
	ref := r.c.batchRef()
	r.send(ircmsg.MakeMessage(nil, serverName, "BATCH", append([]string{"+" + ref, kind}, params...)...))
	for _, line := range lines {
		r.send(inBatch(line, ref))
	}
	r.send(ircmsg.MakeMessage(nil, serverName, "BATCH", "-"+ref))
}

// inBatch puts a line in a batch unless it is already in one.
func inBatch(line ircmsg.Message, ref string) ircmsg.Message {
	if line.HasTag("batch") {
		return line
	}
	tags := line.AllTags()
	if tags == nil {
		tags = make(map[string]string, 1)
	}
	tags["batch"] = ref
	return ircmsg.MakeMessage(tags, line.Source, line.Command, line.Params...)
}

// flush ends a labeled answer once. Lines sent afterwards go out at once.
// The label goes out even when the command itself turned labeled-response
// off, since the client asked for it when it sent the command.
func (r *response) flush() {
	if r.label == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return
	}
	r.done = true
	switch {
	case r.ref != "":
		r.c.send(ircmsg.MakeMessage(nil, serverName, "BATCH", "-"+r.ref))
	case r.first != nil:
		r.c.sendLabeled(r.withLabel(*r.first))
		r.first = nil
	default:
		r.c.sendLabeled(r.withLabel(ircmsg.MakeMessage(nil, serverName, "ACK")))
	}
}
