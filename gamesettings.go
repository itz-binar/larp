package main

// Game settings, set for this PC by ITZBINAR (options.ini: game_settings).
//
// The game layer keeps the F10 menu's picture options in data\<title>\settings.ini, `key = value`
// lines under [picture] / [untested] headers, read by key. ITZBINAR writes there, once per
// recipe, only the options that make the picture and the frame rate on this PC: the output size
// (the screen's, when it is one the game has), the upscaler and its mode and sharpening, frame
// generation and its generator, Reflex, the texture detail and NVIDIA's CVV. Each value is one
// the option takes, as the menu writes it; every other line and comment stays. After that the
// F10 menu is the player's: the same recipe is not written again, so a change made in F10 stays,
// until game_settings or the recipe changes.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

// TitleID is GTA 6's title id: the game layer's data folder for it.
const TitleID = "7952987A"

// GameSettingsPath is the game layer's settings file for the title, under the data folder.
func GameSettingsPath(dataDir string) string {
	return filepath.Join(dataDir, TitleID, "settings.ini")
}

// GameRecipe is what game_settings writes, and why.
type GameRecipe struct {
	Name   string
	Values [][2]string
}

// Signature tells one recipe from another (the state keeps the one written).
func (r GameRecipe) Signature() string {
	h := sha256.New()
	for _, kv := range r.Values {
		fmt.Fprintf(h, "%s=%s\n", kv[0], kv[1])
	}
	return r.Name + ":" + hex.EncodeToString(h.Sum(nil))[:12]
}

// Summary is the recipe in one line for the console and the window.
func (r GameRecipe) Summary() string {
	v := map[string]string{}
	for _, kv := range r.Values {
		v[kv[0]] = kv[1]
	}
	parts := []string{}
	if s := v["resolution"]; s != "" {
		parts = append(parts, s)
	}
	if u := v["upscaler"]; u != "" && u != "off" {
		parts = append(parts, strings.ToUpper(u)+" "+v["upscaler_mode"])
	}
	if f := v["frame_generation"]; f != "" && f != "off" {
		parts = append(parts, "frame generation "+f)
	}
	if v["reflex"] == "on" {
		parts = append(parts, "Reflex")
	}
	if t := v["texture_detail"]; t != "" {
		parts = append(parts, t+" textures")
	}
	return strings.Join(parts, ", ")
}

// gameSizes are the output sizes the game has (the layer's resolution option).
var gameSizes = map[string]bool{
	"3840x2160": true, "5120x1440": true, "3440x1440": true, "2560x1440": true,
	"1920x1080": true, "1664x936": true, "1280x720": true,
}

// rtxGeneration is an NVIDIA RTX card's series (20, 30, 40, 50...), 0 when not one.
func rtxGeneration(gpu string) int {
	f := strings.Fields(strings.ToUpper(gpu))
	for i, w := range f {
		if w == "RTX" && i+1 < len(f) {
			n := 0
			for _, c := range f[i+1] {
				if c < '0' || c > '9' {
					break
				}
				n = n*10 + int(c-'0')
			}
			if n >= 2000 && n < 10000 {
				return n / 100
			}
		}
	}
	return 0
}

// PickGameSettings is the recipe for game_settings on this PC (screen w x h, 0 if unknown):
//
//	quality  upscaled from 2/3 of the output (DLSS or FSR quality), sharpening 0.3
//	fps      from 0.58 (balanced), sharpening 0.4: more frames, a little softer
//	auto     quality
//
// NVIDIA RTX 40 and later: DLSS with DLSS frame generation 2x, Reflex and CVV on. RTX 20/30: DLSS
// without frame generation (theirs is FSR's, left to the player). AMD: FSR with FSR frame
// generation 2x. Full textures from 10 GB of video memory, one level down under it. Nothing for
// another card, or "off".
func PickGameSettings(mode string, h Hardware, w, hgt int) (GameRecipe, bool) {
	if mode == "off" {
		return GameRecipe{}, false
	}
	if mode == "auto" || mode == "" {
		mode = "quality"
	}
	upMode, sharp := "quality", "0.3"
	if mode == "fps" {
		upMode, sharp = "balanced", "0.4"
	}
	var v [][2]string
	if size := fmt.Sprintf("%dx%d", w, hgt); gameSizes[size] {
		v = append(v, [2]string{"resolution", size})
	}
	textures := "full"
	if h.VramMB > 0 && h.VramGB() < 10 {
		textures = "1 level down"
	}
	switch h.Vendor() {
	case "nvidia":
		gen := rtxGeneration(h.GPU)
		if gen == 0 {
			return GameRecipe{}, false
		}
		v = append(v, [2]string{"upscaler", "dlss"}, [2]string{"upscaler_mode", upMode}, [2]string{"upscaler_sharpening", sharp})
		if gen >= 40 {
			v = append(v, [2]string{"frame_generation", "2x"}, [2]string{"frame_generator", "dlss"})
		} else {
			v = append(v, [2]string{"frame_generation", "off"})
		}
		v = append(v, [2]string{"reflex", "on"}, [2]string{"texture_detail", textures}, [2]string{"nvapi_cvv", "on"})
	case "amd":
		v = append(v, [2]string{"upscaler", "fsr"}, [2]string{"upscaler_mode", upMode}, [2]string{"upscaler_sharpening", sharp},
			[2]string{"frame_generation", "2x"}, [2]string{"frame_generator", "fsr"}, [2]string{"texture_detail", textures})
	default:
		return GameRecipe{}, false
	}
	return GameRecipe{Name: mode, Values: v}, true
}

// iniEntry is a settings line's key and its inline comment, as the layer reads it.
func iniEntry(line string) (key, comment string, ok bool) {
	t := strings.TrimSpace(line)
	if t == "" || strings.HasPrefix(t, ";") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "[") {
		return "", "", false
	}
	k, val, found := strings.Cut(t, "=")
	if !found {
		return "", "", false
	}
	if i := strings.IndexAny(val, ";#"); i >= 0 {
		comment = strings.TrimRight(val[i:], " \t")
	}
	return strings.TrimSpace(k), comment, true
}

// SetIniValues puts `key = value` lines in a settings text as the layer's own menu does: in place
// of the key's last line (its inline comment kept), else after the last entry of [picture], else
// in a [picture] section at the end. Every other line stays.
func SetIniValues(text string, values [][2]string) string {
	text = strings.TrimPrefix(text, "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	for _, kv := range values {
		line := kv[0] + " = " + kv[1]
		done := false
		for i := len(lines) - 1; i >= 0; i-- {
			if k, comment, ok := iniEntry(lines[i]); ok && k == kv[0] {
				if comment != "" {
					lines[i] = line + " " + comment
				} else {
					lines[i] = line
				}
				done = true
				break
			}
		}
		if done {
			continue
		}
		start := -1
		for i, l := range lines {
			if strings.TrimSpace(l) == "[picture]" {
				start = i
				break
			}
		}
		if start < 0 {
			if len(lines) > 0 {
				lines = append(lines, "")
			}
			lines = append(lines, "[picture]", line)
			continue
		}
		end := len(lines)
		for i := start + 1; i < len(lines); i++ {
			if strings.HasPrefix(strings.TrimSpace(lines[i]), "[") {
				end = i
				break
			}
		}
		after := start
		for i := end - 1; i > start; i-- {
			if _, _, ok := iniEntry(lines[i]); ok {
				after = i
				break
			}
		}
		lines = append(lines[:after+1], append([]string{line}, lines[after+1:]...)...)
	}
	return strings.Join(lines, "\n") + "\n"
}

// decodeSettings reads a settings file's bytes as the layer does: UTF-16 with its byte order
// mark (Notepad's "Unicode"), else UTF-8.
func decodeSettings(b []byte) string {
	if len(b) >= 2 && (b[0] == 0xFF && b[1] == 0xFE || b[0] == 0xFE && b[1] == 0xFF) {
		le := b[0] == 0xFF
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			if le {
				u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
			} else {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			}
		}
		return string(utf16.Decode(u))
	}
	return string(b)
}

// WriteGameSettings writes the recipe into the settings file (made, with its folder, if missing),
// as UTF-8, by a new file put in place of the old one.
func WriteGameSettings(path string, r GameRecipe) error {
	var text string
	if b, err := os.ReadFile(path); err == nil {
		text = decodeSettings(b)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".itzbinar-tmp"
	if err := os.WriteFile(tmp, []byte(SetIniValues(text, r.Values)), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
