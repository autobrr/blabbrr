package fish

import (
	"errors"
	"math/rand/v2"
	"strings"
	"testing"
)

var salt = [block]byte{1, 2, 3, 4, 5, 6, 7, 8}

var vectors = []struct {
	key, text, blocks, chained string
}{
	{"key", "Hello123", "30S5O/wdEv90", "82HzmFyN5HZHVDC5nRqMcA=="},
	{"blowfish", "hello world", "XkRX.1q1Am41qp/L1/F80.K.", "x82uW0AVloLHLe2wKzXf9QCAsaC6dLvW"},
	{"a", "x", "8A8o11.hus9.", "ukYDW8m9q7JtX9jTlr7a4g=="},
	{"s3cr3t-Key!", "naïve café ☕ 你好 😎", "2jVWY.xAUHg0HFMts0Og2A/1rC2M10k1k9/1ZhgfA0mcnX2.", "GUgJSvgybHHtSOB79Bmi4B11KY+hY3p52ZH6oM9FsYLjmDKtG+JwOQ=="},
	{
		"0123456789012345678901234567890123456789012345678901234", "56 byte key minus one, multi block message text",
		"gUteE/ZBjsK1oMDSr/Pm4tL/lKavi0MQkcV/vIEGV/c1J911REfrQ15/Uyf0duN1f04f.bd.", "2kOvdl1qRihnReZJFqHIYyNncgkwSgfwI9lx6eDbFGI5+9UlFDHiJbR8mVhC6mgHvl43HAZKzCk=",
	},
	{
		"01234567890123456789012345678901234567890123456789012345", "exactly 56 bytes of key",
		"3Nvz5/Zr/kS.fdKOg.VdeDK/qFkBS1RSUCo/", "54TUQL1DZr4TAaDMEIEbNhHX/US2Lpae5is7e8Yy1Vw=",
	},
}

func keyed(t *testing.T, secret string, cbc bool) *Cipher {
	t.Helper()
	made, err := New(secret, cbc)
	if err != nil {
		t.Fatalf("key %q: %v", secret, err)
	}
	return made
}

func opened(t *testing.T, key *Cipher, sealed string) string {
	t.Helper()
	text, err := key.Open(sealed)
	if err != nil {
		t.Fatalf("open %q: %v", sealed, err)
	}
	return text
}

func TestSealingMatchesWhatOpenSSLAndTheFishAlphabetProduce(t *testing.T) {
	for _, vector := range vectors {
		if got := keyed(t, vector.key, false).seal(vector.text, salt); got != "+OK "+vector.blocks { //nolint:gosec // G407: the known answers were made with this salt
			t.Errorf("ECB of %q under %q = %q, want +OK %s", vector.text, vector.key, got, vector.blocks)
		}
		if got := keyed(t, vector.key, true).seal(vector.text, salt); got != "+OK *"+vector.chained {
			t.Errorf("CBC of %q under %q = %q, want +OK *%s", vector.text, vector.key, got, vector.chained)
		}
	}
}

func TestOpeningReadsBothModesWhateverModeTheKeySends(t *testing.T) {
	for _, vector := range vectors {
		for _, cbc := range []bool{false, true} {
			key := keyed(t, vector.key, cbc)
			for _, sealed := range []string{"+OK " + vector.blocks, "mcps " + vector.blocks, "+OK *" + vector.chained, "+OK *" + strings.TrimRight(vector.chained, "=")} {
				if !Sealed(sealed) {
					t.Errorf("%q should look sealed", sealed)
				}
				if got := opened(t, key, sealed); got != vector.text {
					t.Errorf("open %q under %q = %q, want %q", sealed, vector.key, got, vector.text)
				}
			}
		}
	}
}

func TestAFreshSealOpensAgainAndChainedSealsNeverRepeat(t *testing.T) {
	for _, cbc := range []bool{false, true} {
		key := keyed(t, "between friends", cbc)
		for _, text := range []string{"a", "12345678", "123456789", "\x02bold\x02 and \x0304red\x03", "tab\tstays", strings.Repeat("ü", 100)} {
			first, err := key.Seal(text)
			if err != nil {
				t.Fatal(err)
			}
			if got := opened(t, key, first); got != text {
				t.Errorf("cbc=%v: %q came back as %q", cbc, text, got)
			}
			second, err := key.Seal(text)
			if err != nil {
				t.Fatal(err)
			}
			if (first == second) == cbc {
				t.Errorf("cbc=%v: sealing %q twice gave %q and %q", cbc, text, first, second)
			}
		}
	}
}

func TestTheWrongKeyIsNoticedInsteadOfShowingNoise(t *testing.T) {
	for _, cbc := range []bool{false, true} {
		right, wrong := keyed(t, "the right key", cbc), keyed(t, "the wrong key", cbc)
		for _, text := range []string{"a longer line that fills several blocks of text", "short"} {
			if got, err := wrong.Open(right.seal(text, salt)); !errors.Is(err, ErrGarbled) {
				t.Errorf("cbc=%v: the wrong key read %q as %q, err %v", cbc, text, got, err)
			}
		}
	}
}

func TestTheWrongKeyRarelyPassesNoiseOffAsALongLine(t *testing.T) {
	const lines, allowed = 20000, 12
	right, wrong := keyed(t, "the right key", false), keyed(t, "the wrong key", false)
	draw := rand.New(rand.NewPCG(1, 2))
	passed := 0
	for range lines {
		text := make([]byte, 5*block)
		for at := range text {
			text[at] = 'a' + byte(draw.IntN(26))
		}
		if _, err := wrong.Open(right.seal(string(text), salt)); err == nil {
			passed++
		}
	}
	if passed > allowed {
		t.Fatalf("the wrong key read %d of %d lines as text, want at most %d", passed, lines, allowed)
	}
}

func TestALineTheServerCutStillShowsItsWholeBlocks(t *testing.T) {
	blocks := keyed(t, "blowfish", false)
	if got := opened(t, blocks, "+OK XkRX.1q1Am41qp/L1/F8"); got != "hello wo" {
		t.Errorf("cut ECB = %q, want the first block", got)
	}
	long := "eight by eight by eight by eight"
	chained := keyed(t, "blowfish", true).seal(long, salt)
	for cut := 1; cut <= 4; cut++ {
		if got := opened(t, blocks, chained[:len(chained)-cut]); !strings.HasPrefix(long, got) || len(got) < len(long)-2*block {
			t.Errorf("CBC cut by %d = %q", cut, got)
		}
	}
	split := keyed(t, "blowfish", false).seal("1234567ü then more", salt)
	if got := opened(t, blocks, split[:len("+OK ")+group]); got != "1234567" {
		t.Errorf("a rune cut in half should be dropped, got %q", got)
	}
}

func TestTextAddedAfterTheSealedWordIsNotPassedOffAsSealed(t *testing.T) {
	added := "+OK XkRX.1q1Am41qp/L1/F80.K. and this came from someone else"
	if Sealed(added) {
		t.Errorf("%q should not look sealed", added)
	}
	if got, err := keyed(t, "blowfish", false).Open(added); !errors.Is(err, ErrGarbled) {
		t.Errorf("got %q, err %v", got, err)
	}
	if got := opened(t, keyed(t, "blowfish", false), "+OK XkRX.1q1Am41qp/L1/F80.K.  "); got != "hello world" {
		t.Errorf("blanks at the end should not matter, got %q", got)
	}
}

func TestOlderClientsThatDoNotWriteUTF8StayReadable(t *testing.T) {
	key := keyed(t, "blowfish", false)
	latin := "Gr\xfc\xdfe, sch\xf6n"
	if got := opened(t, key, key.seal(latin, salt)); got != latin {
		t.Errorf("a padded Windows-1252 line should come back as it was sent, got %q", got)
	}
	if got, err := key.Open(key.seal("12345\xfc\xdf8", salt)); !errors.Is(err, ErrGarbled) {
		t.Errorf("without padding nothing proves the key, got %q, err %v", got, err)
	}
	for _, broken := range []string{"two\rlines", "two\nlines", "cut\x00here", "bell\a", "a form\ffeed", "an \x1b[1mescape", "a delete\x7f"} {
		if got, err := key.Open(key.seal(broken, salt)); !errors.Is(err, ErrGarbled) {
			t.Errorf("%q should not open, got %q, err %v", broken, got, err)
		}
		if Sealable(broken) {
			t.Errorf("%q would not open again, so it should not be sealable", broken)
		}
	}
	for _, whole := range []string{"plain", "tab\tbed", "\x02bold\x0f \x0304red\x03 \x1ditalic\x1d", "\x01ACTION waves\x01", "größe 海"} {
		if got := opened(t, key, key.seal(whole, salt)); got != whole || !Sealable(whole) {
			t.Errorf("%q should seal and come back as it was, got %q", whole, got)
		}
	}
}

func TestOrdinaryTextIsNotTakenForSealedText(t *testing.T) {
	for _, text := range []string{"", "hello", "+OK", "+OK ", "+OK sounds good", "+OK *short", "+OK got it, thanks", "mcps hm", "++OK XkRX.1q1Am41qp/L1/F80.K."} {
		if Sealed(text) {
			t.Errorf("%q should not look sealed", text)
		}
	}
	if _, err := keyed(t, "blowfish", false).Open("hello"); !errors.Is(err, ErrGarbled) {
		t.Errorf("plain text should not open, err %v", err)
	}
}

func TestAKeyIsOneToFiftySixBytesAndChainedKeysAreCutThere(t *testing.T) {
	long := strings.Repeat("k", MaxKey) + "more"
	for _, secret := range []string{"", long} {
		if _, err := New(secret, false); !errors.Is(err, ErrKey) {
			t.Errorf("a key of %d bytes should be refused, err %v", len(secret), err)
		}
	}
	if _, err := New("", true); !errors.Is(err, ErrKey) {
		t.Errorf("an empty key should be refused, err %v", err)
	}
	keyed(t, "k", true)
	cut := keyed(t, long, true).seal("as mIRC FiSH does", salt)
	if got := opened(t, keyed(t, long[:MaxKey], true), cut); got != "as mIRC FiSH does" {
		t.Errorf("a longer chained key should work like its first 56 bytes, got %q", got)
	}
}

func TestWhatFitsNeverSealsLongerThanTheRoomOnTheLine(t *testing.T) {
	for _, cbc := range []bool{false, true} {
		key := keyed(t, "blowfish", cbc)
		for budget := -4; budget <= 520; budget++ {
			fits := key.Fits(budget)
			if fits < 0 || fits%block != 0 {
				t.Fatalf("cbc=%v budget %d: %d bytes fit", cbc, budget, fits)
			}
			if fits > 0 {
				if sealed := key.seal(strings.Repeat("x", fits), salt); len(sealed) > budget {
					t.Fatalf("cbc=%v budget %d: %d bytes seal to %d", cbc, budget, fits, len(sealed))
				}
			}
			if sealed := key.seal(strings.Repeat("x", fits+1), salt); len(sealed) <= budget {
				t.Fatalf("cbc=%v budget %d: one more byte than %d would still fit", cbc, budget, fits)
			}
		}
	}
}
