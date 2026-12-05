package plugin

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gdey/markdownshell/audit"
	"github.com/gdey/markdownshell/pluginabi"
)

// TestManager installs, enables, approves and removes a plugin the way
// Settings › Plugins does, checking List and the events at each step.
func TestManager(t *testing.T) {
	dir := t.TempDir()
	log := &memLog{}
	mg := &Manager{Dir: filepath.Join(dir, "plugins"), Store: OpenStore(filepath.Join(dir, "plugins.json")), Log: log, By: "settings"}
	ctx := context.Background()

	if _, err := mg.Install(ctx, echoSource(t)); err != nil {
		t.Fatal(err)
	}
	if f := log.last("plugin.install"); f["plugin"] != "echo" || f["by"] != "settings" {
		t.Errorf("plugin.install: %v", f)
	}
	one := func() Info {
		t.Helper()
		list, err := List(mg.Dir, mg.Store)
		if err != nil || len(list) != 1 {
			t.Fatalf("List: %v %v", list, err)
		}
		return list[0]
	}
	if in := one(); in.Status != StatusOff || len(in.Draws) != 0 || !slices.Equal(in.Langs, []string{"echo", "echo2"}) || in.Version != "1.0.0" {
		t.Errorf("installed: %+v", in)
	}

	if _, err := mg.Enable("echo", []string{"echo2"}); err != nil {
		t.Fatal(err)
	}
	if in := one(); in.Status != StatusOn || !slices.Equal(in.Draws, []string{"echo2"}) {
		t.Errorf("enabled: %+v", in)
	}
	if n := log.count("plugin.grant"); n != 2 {
		t.Errorf("%d plugin.grant, want enabled and lang:echo2", n)
	}
	if _, err := mg.Enable("echo", []string{"nope"}); err == nil {
		t.Error("enabled a language echo doesn't declare")
	}

	// Its files change: it shows changed until approved again, which
	// takes back its languages.
	write(t, filepath.Join(mg.Dir, "echo", "extra.txt"), []byte("new"))
	if in := one(); in.Status != StatusChanged || in.Note == "" {
		t.Errorf("changed: %+v", in)
	}
	changes, m, err := mg.Approve("echo")
	if err != nil || m.Name != "echo" || len(changes) != 1 || changes[0] != (Change{"extra.txt", "added"}) {
		t.Fatalf("Approve: %v %v %v", changes, m.Name, err)
	}
	if in := one(); in.Status == StatusChanged || in.Status == StatusBroken {
		t.Errorf("approved: %+v", in)
	}
	if f := log.last("plugin.install"); f["by"] != "approve" {
		t.Errorf("approve's plugin.install: %v", f)
	}

	if _, err := mg.Enable("echo", nil); err != nil {
		t.Fatal(err)
	}
	if off, err := mg.Disable("echo", []string{"echo"}); err != nil || off {
		t.Errorf("Disable one language: off %v, %v", off, err)
	}
	if off, err := mg.Disable("echo", nil); err != nil || !off {
		t.Errorf("Disable all: off %v, %v", off, err)
	}
	if f := log.last("plugin.revoke"); f["what"] != "enabled" {
		t.Errorf("last plugin.revoke: %v", f)
	}

	// A plugin whose module is gone is broken, and says why.
	if err := os.Remove(filepath.Join(mg.Dir, "echo", ModuleFile)); err != nil {
		t.Fatal(err)
	}
	if in := one(); in.Status != StatusChanged && in.Status != StatusBroken {
		t.Errorf("module gone: %+v", in)
	}

	if err := mg.Remove("echo"); err != nil {
		t.Fatal(err)
	}
	if list, _ := List(mg.Dir, mg.Store); len(list) != 0 {
		t.Errorf("after Remove: %v", list)
	}
	if log.count("plugin.remove") != 1 {
		t.Error("no plugin.remove")
	}
}

// TestReservedFields checks that pluginabi, which can't import audit,
// reserves every field mdsh sets on a plugin's own event, and names the
// fields plugin events share with others as audit does.
func TestReservedFields(t *testing.T) {
	for _, f := range []string{audit.FieldV, audit.FieldSeq, audit.FieldT, audit.FieldEvent, FieldPlugin, audit.FieldBlock, audit.FieldName, audit.FieldActor, audit.FieldBy} {
		if !slices.Contains(pluginabi.ReservedFields, f) {
			t.Errorf("pluginabi.ReservedFields lacks %q", f)
		}
	}
	for abi, a := range map[string]string{
		pluginabi.FieldV: audit.FieldV, pluginabi.FieldSeq: audit.FieldSeq, pluginabi.FieldT: audit.FieldT,
		pluginabi.FieldEvent: audit.FieldEvent, pluginabi.FieldBlock: audit.FieldBlock, pluginabi.FieldName: audit.FieldName,
		pluginabi.FieldActor: audit.FieldActor, pluginabi.FieldBy: audit.FieldBy, pluginabi.FieldVersion: audit.FieldVersion,
		pluginabi.FieldMs: audit.FieldMs, pluginabi.FieldReason: audit.FieldReason, pluginabi.FieldWhat: audit.FieldWhat,
	} {
		if abi != a {
			t.Errorf("pluginabi names a field %q, audit %q", abi, a)
		}
	}
}
