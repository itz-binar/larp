package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPickGameSettingsByCard(t *testing.T) {
	rtx50 := Hardware{GPU: "NVIDIA GeForce RTX 5080", VendorID: 0x10DE, VramMB: 16303}
	r, ok := PickGameSettings("auto", rtx50, 1920, 1080)
	if !ok || r.Name != "quality" {
		t.Fatal(r, ok)
	}
	want := "resolution=1920x1080 upscaler=dlss upscaler_mode=quality upscaler_sharpening=0.3 frame_generation=2x frame_generator=dlss reflex=on texture_detail=full nvapi_cvv=on"
	var got []string
	for _, kv := range r.Values {
		got = append(got, kv[0]+"="+kv[1])
	}
	if strings.Join(got, " ") != want {
		t.Fatal(strings.Join(got, " "))
	}
	if r.Summary() != "1920x1080, DLSS quality, frame generation 2x, Reflex, full textures" {
		t.Fatal(r.Summary())
	}
	fps, _ := PickGameSettings("fps", rtx50, 1920, 1080)
	if fps.Signature() == r.Signature() || !strings.Contains(fps.Summary(), "DLSS balanced") {
		t.Fatal(fps.Summary())
	}
	// RTX 30: no DLSS frame generation; 8 GB: textures one level down; a screen size the game
	// does not have: left alone.
	rtx30, _ := PickGameSettings("auto", Hardware{GPU: "NVIDIA GeForce RTX 3070", VendorID: 0x10DE, VramMB: 8192}, 1366, 768)
	s := rtx30.Summary()
	if !strings.HasPrefix(s, "DLSS quality, Reflex, 1 level down textures") {
		t.Fatal(s)
	}
	amd, _ := PickGameSettings("auto", Hardware{GPU: "AMD Radeon RX 7900 XTX", VendorID: 0x1002, VramMB: 24576}, 2560, 1440)
	if amd.Summary() != "2560x1440, FSR quality, frame generation 2x, full textures" {
		t.Fatal(amd.Summary())
	}
	for _, c := range []struct {
		mode string
		h    Hardware
	}{
		{"off", rtx50},
		{"auto", Hardware{GPU: "NVIDIA GeForce GTX 1080", VendorID: 0x10DE}},
		{"auto", Hardware{GPU: "Intel Arc A770", VendorID: 0x8086}},
	} {
		if _, ok := PickGameSettings(c.mode, c.h, 1920, 1080); ok {
			t.Errorf("%s %s: a recipe", c.mode, c.h.GPU)
		}
	}
	if rtxGeneration("NVIDIA GeForce RTX 4060 Laptop GPU") != 40 || rtxGeneration("NVIDIA RTX A4000") != 0 {
		t.Fatal("rtxGeneration")
	}
}

func TestSetIniValuesLikeTheMenu(t *testing.T) {
	in := "\uFEFF; settings\r\n[picture]\r\nupscaler = off ; mine\r\nreflex = off\r\nupscaler = fsr\r\n\r\n[untested]\r\ndesired_fps = 60\r\n"
	out := SetIniValues(in, [][2]string{{"upscaler", "dlss"}, {"texture_detail", "full"}, {"reflex", "on"}})
	want := "; settings\n[picture]\nupscaler = off ; mine\nreflex = on\nupscaler = dlss\ntexture_detail = full\n\n[untested]\ndesired_fps = 60\n"
	if out != want {
		t.Fatalf("%q", out)
	}
	if got := SetIniValues("", [][2]string{{"reflex", "on"}}); got != "[picture]\nreflex = on\n" {
		t.Fatalf("%q", got)
	}
	if got := SetIniValues("[untested]\ntaa = on\n", [][2]string{{"reflex", "on"}}); got != "[untested]\ntaa = on\n\n[picture]\nreflex = on\n" {
		t.Fatalf("%q", got)
	}
	// The inline comment of the key's last line stays after the new value.
	if got := SetIniValues("[picture]\nreflex = off # was off\n", [][2]string{{"reflex", "on"}}); got != "[picture]\nreflex = on # was off\n" {
		t.Fatalf("%q", got)
	}
}

func TestWriteGameSettingsReadsUTF16AndMakesTheFolder(t *testing.T) {
	data := t.TempDir()
	p := GameSettingsPath(data)
	r := GameRecipe{Name: "quality", Values: [][2]string{{"reflex", "on"}}}
	if err := WriteGameSettings(p, r); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "[picture]\nreflex = on\n" || filepath.Base(filepath.Dir(p)) != TitleID {
		t.Fatalf("%q", b)
	}
	// Saved by Notepad as "Unicode": read, and written back as UTF-8.
	u := []byte{0xFF, 0xFE}
	for _, c := range "[picture]\r\nreflex = off\r\n" {
		u = append(u, byte(c), 0)
	}
	os.WriteFile(p, u, 0o644)
	if err := WriteGameSettings(p, r); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "[picture]\nreflex = on\n" {
		t.Fatalf("%q", b)
	}
	if o, _ := ParseOptions(DefaultOptionsIni); o.GameSettings != "auto" {
		t.Fatal(o.GameSettings)
	}
}
