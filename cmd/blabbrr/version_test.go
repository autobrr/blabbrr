package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type checkout struct {
	t   *testing.T
	dir string
}

func newCheckout(t *testing.T) checkout {
	t.Helper()
	c := checkout{t, t.TempDir()}
	c.addScript()
	c.git("init", "--quiet", "--initial-branch=main")
	c.git("add", ".")
	return c
}

func (c checkout) addScript() {
	c.t.Helper()
	if err := os.CopyFS(filepath.Join(c.dir, ".github"), os.DirFS("../../.github")); err != nil {
		c.t.Fatal(err)
	}
}

func (c checkout) command(name string, args ...string) *exec.Cmd {
	command := exec.CommandContext(c.t.Context(), name, args...)
	command.Dir = c.dir
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			command.Env = append(command.Env, entry)
		}
	}
	command.Env = append(command.Env,
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_AUTHOR_DATE=2020-01-01T00:00:00Z",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid", "GIT_COMMITTER_DATE=2026-12-19T01:30:00+10:00")
	return command
}

func (c checkout) git(args ...string) string {
	c.t.Helper()
	out, err := c.command("git", args...).CombinedOutput()
	if err != nil {
		c.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (c checkout) commit() {
	c.t.Helper()
	c.git("commit", "--quiet", "--allow-empty", "--message=change")
}

func (c checkout) script() *exec.Cmd {
	return c.command("sh", filepath.Join(c.dir, ".github", "version.sh"))
}

func (c checkout) wantVersion(want string) {
	c.t.Helper()
	if out, err := c.script().CombinedOutput(); err != nil || string(out) != want+"\n" {
		c.t.Fatalf("the version is %q %v, want %q", out, err, want)
	}
}

func (c checkout) wantNightly(base string) {
	c.t.Helper()
	c.wantVersion(base + "-nightly.20261218153000+" + c.git("rev-parse", "HEAD")[:7])
}

func (c checkout) wantRefusal(reason string) {
	c.t.Helper()
	out, err := c.script().CombinedOutput()
	if err == nil || !strings.Contains(string(out), reason) {
		c.t.Fatalf("the script said %q %v, want a refusal that mentions %q", out, err, reason)
	}
}

func TestVersionBeforeTheFirstTag(t *testing.T) {
	c := newCheckout(t)
	c.commit()
	c.wantNightly("0.0.1")
	c.git("tag", "nightly")
	c.git("tag", "vnext")
	c.git("tag", "v1")
	c.wantNightly("0.0.1")
}

func TestVersionFollowsTheTags(t *testing.T) {
	c := newCheckout(t)
	c.commit()
	c.git("tag", "v0.9.0")
	c.wantVersion("0.9.0")
	c.commit()
	c.wantNightly("0.9.1")

	c.git("tag", "--annotate", "--message=release", "v0.10.0")
	c.wantVersion("0.10.0")
	c.commit()
	c.wantNightly("0.10.1")

	c.git("tag", "v0.11.0-rc.2")
	c.git("tag", "v0.11.0-rc.10")
	c.wantVersion("0.11.0-rc.10")
	c.commit()
	c.wantNightly("0.10.1")
	c.git("tag", "v0.11.0-rc.11")
	c.git("tag", "v0.11.0")
	c.wantVersion("0.11.0")

	c.git("switch", "--quiet", "--create=support")
	c.git("commit", "--quiet", "--allow-empty", "--message=support")
	c.git("tag", "v9.0.0")
	c.git("switch", "--quiet", "main")
	c.commit()
	c.wantNightly("0.11.1")
}

func TestVersionNeedsTheHistoryAndTags(t *testing.T) {
	c := newCheckout(t)
	c.commit()
	c.git("tag", "v0.3.0")
	c.commit()
	clone := func(args ...string) checkout {
		dir := filepath.Join(t.TempDir(), "clone")
		c.git(append([]string{"clone", "--quiet", "--depth=1", "file://" + c.dir, dir}, args...)...)
		return checkout{t, dir}
	}
	clone("--branch=v0.3.0").wantVersion("0.3.0")

	shallow := clone()
	shallow.wantRefusal("git fetch --unshallow --tags")
	shallow.git("fetch", "--quiet", "--unshallow", "--tags")
	shallow.wantNightly("0.3.1")
}

func TestVersionStopsWhenGitCannotListTheTags(t *testing.T) {
	c := newCheckout(t)
	c.commit()
	c.git("tag", "v0.3.0")
	c.git("config", "tag.sort", "invalid")
	c.wantRefusal("invalid")
}

func TestVersionIgnoresAnotherProjectsRepository(t *testing.T) {
	c := newCheckout(t)
	c.commit()
	c.git("tag", "v7.0.0")
	source := checkout{t, filepath.Join(c.dir, "blabbrr")}
	source.addScript()
	source.wantRefusal("Git checkout")
}

func TestVersionFlag(t *testing.T) {
	if out, err := runBlabbrr(t, "", "--version"); err != nil || out != "blabbrr version "+version+"\n" {
		t.Fatalf("--version said %q %v", out, err)
	}
	if version != "dev" {
		t.Fatalf("an unstamped build is %q, want dev", version)
	}
}
