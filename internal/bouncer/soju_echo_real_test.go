package bouncer

import (
	"crypto/rand"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/s0up4200/blabbrr/internal/backlog/backlogtest"
	"github.com/s0up4200/blabbrr/internal/simnet"
)

func TestYourMessageShowsOnceAndAsYoursAfterTheConnectionDropsBeforeItsEcho(t *testing.T) {
	t.Parallel()
	const text = "cut before its echo"
	for _, soju := range [][2]string{{"v0.8.2", "db"}, {"v0.8.2", "fs"}, {"v0.11.1", "db"}, {"v0.11.1", "fs"}} {
		for _, ids := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s %s message IDs %v", soju[0], soju[1], ids), func(t *testing.T) {
				t.Parallel()
				options := simnet.Options{}
				if !ids {
					options.Lacks = []string{"message-tags", "labeled-response", "echo-message"}
				}
				rig := startRig(t, soju[0], soju[1], options, backlogtest.SojuTalk{})
				reader := startReader(t, t.TempDir()+"/chat.db")
				network := reader.importSim(t, rig.wire.address, false)
				for _, line := range []string{"one", "two"} {
					reader.hearsLive(t, network)
					rig.talk.sayEverywhere(line)
					waitForLine(t, reader.chat, network, "#lounge", line)
					waitForLine(t, reader.chat, network, "zephyr", line)
				}
				rest(t.Context(), 50*time.Millisecond)
				var dropped atomic.Bool
				rig.wire.watch(func(out bool, data string) bool {
					if !out && strings.Contains(data, text) {
						return !dropped.CompareAndSwap(false, true)
					}
					return true
				})
				for _, room := range []string{"#lounge", "zephyr"} {
					dropped.Store(false)
					if err := saySame(t.Context(), reader.chat, network, personalMessage{room: room, text: text, tag: rand.Text()}); err != nil {
						t.Fatal(err)
					}
					reader.hearsLive(t, network)
					rig.talk.sayEverywhere("after " + room)
					waitForLine(t, reader.chat, network, room, "after "+room)
				}
				for _, room := range []string{"#lounge", "zephyr"} {
					buffer, err := reader.chat.reader.BufferNamed(t.Context(), network, room)
					if err != nil {
						t.Fatal(err)
					}
					var mine []string
					for _, message := range wholeRoom(t, reader.chat, buffer.ID) {
						if message.Text == text {
							mine = append(mine, fmt.Sprintf("%s, own %v, unconfirmed %v", message.Nick, message.Self, message.Unconfirmed))
						}
					}
					if len(mine) != 1 || mine[0] != "silt, own true, unconfirmed false" {
						t.Errorf("%s shows the message as %q", room, mine)
					}
				}
			})
		}
	}
}
