package trackout

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCustomPresetStoreOwnerScopedAndPersistent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "presets.json")
	store := NewPresetStore(path)
	preset := Preset{
		Name:        "我的MP3",
		Format:      "mp3",
		BitrateKbps: 256,
		SampleRate:  44100,
		Channels:    1,
	}

	if _, err := store.Save("ownerA", preset); err != nil {
		t.Fatalf("save preset: %v", err)
	}
	listA := store.List("ownerA")
	if len(listA) != 1 || listA[0].Name != preset.Name {
		t.Fatalf("ownerA presets = %+v", listA)
	}
	if listA[0].Description != customPresetLabel || listA[0].Format != "mp3" ||
		listA[0].BitrateKbps != 256 || listA[0].SampleRate != 44100 || listA[0].Channels != 1 {
		t.Fatalf("preset fields lost: %+v", listA[0])
	}
	if len(store.List("ownerB")) != 0 {
		t.Fatal("preset must not leak to another owner")
	}

	reloaded := NewPresetStore(path)
	if len(reloaded.List("ownerA")) != 1 || len(reloaded.List("ownerB")) != 0 {
		t.Fatalf("persisted presets = ownerA %+v, ownerB %+v", reloaded.List("ownerA"), reloaded.List("ownerB"))
	}

	if _, err := store.Save("ownerA", Preset{Name: "我的MP3", Format: "flac"}); err != nil {
		t.Fatalf("replace preset: %v", err)
	}
	if listA = store.List("ownerA"); len(listA) != 1 || listA[0].Format != "flac" {
		t.Fatalf("replace did not update preset: %+v", listA)
	}

	if _, err := store.Delete("ownerB", preset.Name); err == nil {
		t.Fatal("other owner must not delete the preset")
	}
	if _, err := store.Delete("ownerA", preset.Name); err != nil {
		t.Fatalf("delete preset: %v", err)
	}
	if len(store.List("ownerA")) != 0 {
		t.Fatal("preset was not removed")
	}
	if len(NewPresetStore(path).List("ownerA")) != 0 {
		t.Fatal("deleted preset survived reload")
	}
}

func TestValidatePresetRejectsBadInput(t *testing.T) {
	cases := []struct {
		name   string
		preset Preset
	}{
		{"empty name", Preset{Name: "  ", Format: "mp3"}},
		{"built-in name", Preset{Name: builtInPresets[0].Name, Format: "mp3"}},
		{"path separator", Preset{Name: "a/b", Format: "mp3"}},
		{"too long", Preset{Name: strings.Repeat("字", maxPresetNameLength+1), Format: "mp3"}},
		{"bad format", Preset{Name: "ogg", Format: "ogg"}},
		{"bad sample rate", Preset{Name: "bad rate", Format: "mp3", SampleRate: 12345}},
		{"bad channels", Preset{Name: "bad channels", Format: "mp3", Channels: 6}},
	}
	for _, item := range cases {
		if _, err := ValidatePreset(item.preset); err == nil {
			t.Fatalf("%s should fail validation", item.name)
		}
	}
}
