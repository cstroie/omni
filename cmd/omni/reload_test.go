package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cstroie/omni/internal/bot"
)

func TestReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "omni.conf")
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("omni.conf", "[bot]\nname = OMNI\nowner = YO6XXX\ndisable = sota\nrate_burst = 2\n")
	conf, err := loadConfig(path, false)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	d := &daemon{conf: conf, log: log, name: "OMNI"}
	d.bot = bot.New(conf, nil, log, nil, "test")
	for _, s := range d.bot.Services() {
		d.services = append(d.services, s.Name())
	}
	if _, ok := d.bot.Lookup("wx"); !ok {
		t.Fatal("wx should be enabled")
	}

	write("omni.conf", "[bot]\nname = NEWNAME\nowner = YO6XXX\ndisable = sota, wx\nadmins = YO9ABC\nrate_burst = 9\nmax_parts = 4\n")
	write("keys.conf", "[aprsfi]\nkey = SECRETKEY\n")
	d.reload(path)
	if !d.bot.IsAdmin("YO9ABC-7") {
		t.Error("new admin not applied")
	}
	if _, ok := d.bot.Lookup("wx"); ok {
		t.Error("wx still enabled after bot.disable")
	}
	if k, _ := d.bot.Loc.APRSfi(); k != "SECRETKEY" {
		t.Errorf("aprs.fi key %q", k)
	}
	if got := d.conf.Int("bot.max_parts", 3); got != 4 {
		t.Errorf("max_parts %d", got)
	}
	if got := d.conf.String("bot.name", ""); got != "OMNI" {
		t.Errorf("bot.name changed live to %q", got)
	}
	out := logs.String()
	if !strings.Contains(out, "need a restart") || !strings.Contains(out, "bot.name") {
		t.Errorf("no restart notice: %s", out)
	}
	if !strings.Contains(out, "aprsfi.key") || strings.Contains(out, "SECRETKEY") {
		t.Errorf("applied keys, no values: %s", out)
	}

	// A broken file keeps the running config.
	logs.Reset()
	write("omni.conf", "[bot\n")
	d.reload(path)
	if !strings.Contains(logs.String(), "reload failed") || !d.bot.IsAdmin("YO9ABC") {
		t.Errorf("broken reload: %s", logs.String())
	}

	// Enabling a service needs a restart.
	logs.Reset()
	write("omni.conf", "[bot]\nname = OMNI\nowner = YO6XXX\ndisable = sota, wx, repeater\n")
	d.reload(path)
	if !strings.Contains(logs.String(), "services") {
		t.Errorf("service change not reported: %s", logs.String())
	}
}
