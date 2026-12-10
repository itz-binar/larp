// ITZBINAR: the look of the console.
// True colour (24-bit) where the console takes ANSI sequences (Windows 10 and 11), plain text where not.
package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

var colorOK bool

type rgb struct{ r, g, b int }

var (
	pAccent = rgb{0, 212, 255}   // cyan
	pViolet = rgb{150, 80, 255}  // violet
	pText   = rgb{232, 235, 242} // body text
	pMuted  = rgb{128, 136, 155} // labels, hints
	pLine   = rgb{52, 58, 74}    // rules
	pGreen  = rgb{64, 222, 140}
	pAmber  = rgb{255, 190, 70}
	pRed    = rgb{255, 92, 104}
	pDark   = rgb{12, 14, 22} // text on a bright badge
	pBadge  = rgb{30, 35, 50} // badge background
)

// Names the rest of the program uses.
var (
	cWhite  = fg(pText)
	cGray   = fg(pMuted)
	cCyan   = fg(pAccent)
	cGreen  = fg(pGreen)
	cYellow = fg(pAmber)
	cRed    = fg(pRed)
)

const reset = "\x1b[0m"

func fg(c rgb) string { return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", c.r, c.g, c.b) }
func bg(c rgb) string { return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", c.r, c.g, c.b) }

func col(c, s string) string {
	if !colorOK {
		return s
	}
	return c + s + reset
}

func mix(a, b rgb, t float64) rgb {
	return rgb{a.r + int(float64(b.r-a.r)*t), a.g + int(float64(b.g-a.g)*t), a.b + int(float64(b.b-a.b)*t)}
}

// gradient colours each character from cyan to violet across the given width.
func gradient(s string, width int) string {
	if !colorOK {
		return s
	}
	var b strings.Builder
	i := 0
	for _, r := range s {
		if r == ' ' {
			b.WriteRune(r)
		} else {
			b.WriteString(fg(mix(pAccent, pViolet, float64(i)/float64(width))))
			b.WriteRune(r)
		}
		i++
	}
	b.WriteString(reset)
	return b.String()
}

const width = 74

func say(c, s string) { fmt.Println(col(c, s)) }
func rule()           { fmt.Println("  " + col(fg(pLine), strings.Repeat("─", width-2))) }

func pad(s string, n int) string {
	if l := utf8.RuneCountInString(s); l < n {
		return s + strings.Repeat(" ", n-l)
	}
	return s
}

// section draws a heading: a bright tag and a rule to the right edge.
func section(title string) {
	fmt.Println()
	if !colorOK {
		fmt.Println("  [" + title + "] " + strings.Repeat("-", width-6-len(title)))
		return
	}
	rest := width - 5 - utf8.RuneCountInString(title)
	fmt.Println("  " + bg(pAccent) + fg(pDark) + "\x1b[1m " + title + " " + reset + " " + col(fg(pLine), strings.Repeat("─", rest)))
}

func field(name, value, c string) {
	fmt.Println(col(cGray, "    "+pad(name, 15)) + col(c, value))
}

// item is a menu line: key badge, text, hint. A primary item gets a bright badge.
func item(key, text, hint string)    { menuLine(key, text, hint, false) }
func primary(key, text, hint string) { menuLine(key, text, hint, true) }

func menuLine(key, text, hint string, main bool) {
	if !colorOK {
		fmt.Printf("    [%s] %s %s\n", key, pad(text, 28), hint)
		return
	}
	badge := bg(pBadge) + fg(pAccent) + "\x1b[1m " + key + " " + reset
	t := fg(pText)
	if main {
		badge = bg(pAccent) + fg(pDark) + "\x1b[1m " + key + " " + reset
		t = fg(pAccent) + "\x1b[1m"
	}
	fmt.Println("    " + badge + "  " + t + pad(text, 28) + reset + col(cGray, hint))
}

// pill is a small coloured tag, as the tier.
func pill(text string, c rgb) string {
	if !colorOK {
		return "[" + text + "]"
	}
	return bg(c) + fg(pDark) + "\x1b[1m " + text + " " + reset
}

var stdin = bufio.NewReader(os.Stdin)

func ask(prompt string) string {
	fmt.Print("\n  " + col(cCyan, "›") + " " + col(cWhite, prompt) + " ")
	s, _ := stdin.ReadString('\n')
	return strings.TrimSpace(s)
}
func pause() { ask("Press Enter to continue") }

func clearScreen() {
	if colorOK {
		fmt.Print("\x1b[2J\x1b[3J\x1b[H")
	}
}

// Only full blocks: every console font draws them the same height.
var logoRows = []string{
	"████ ██████ ██████ █████  ████ ██   ██  ████  █████ ",
	" ██    ██      ██  ██  ██  ██  ███  ██ ██  ██ ██  ██",
	" ██    ██     ██   █████   ██  ██ █ ██ ██████ █████ ",
	" ██    ██    ██    ██  ██  ██  ██  ███ ██  ██ ██ ██ ",
	"████   ██   ██████ █████  ████ ██   ██ ██  ██ ██  ██",
}

var plainLogo = []string{
	"#### ###### ###### #####  #### ##   ##  ####  ##### ",
	" ##    ##      ##  ##  ##  ##  ###  ## ##  ## ##  ##",
	" ##    ##     ##   #####   ##  ## # ## ###### ##### ",
	" ##    ##    ##    ##  ##  ##  ##  ### ##  ## ## ## ",
	"####   ##   ###### #####  #### ##   ## ##  ## ##  ##",
}

func banner() {
	clearScreen()
	setTitle(fmt.Sprintf("%s %s - %s Edition", Edition, Version, Brand))
	fmt.Println()
	if colorOK {
		for _, r := range logoRows {
			fmt.Println("   " + gradient(r, utf8.RuneCountInString(logoRows[0])))
		}
	} else {
		for _, r := range plainLogo {
			fmt.Println("   " + r)
		}
	}
	fmt.Println()
	fmt.Println("   " + col(fg(pText)+"\x1b[1m", Edition+" "+Version) + col(cGray, "  ·  ") + col(cCyan, Brand+" Edition"))
	fmt.Println("   " + col(cGray, "Telegram ") + col(cWhite, "itz_binar01") + col(cGray, "  ·  TikTok ") + col(cWhite, "itz._.binar"))
	say(cGray, "   t.me/itz_binar01  ·  tiktok @itz._.binar  ·  licences: README-ITZBINAR.txt")
}

// status rewrites one line in place, for the live line while the game runs.
func status(s string) {
	if colorOK {
		fmt.Print("\r\x1b[2K" + s)
	} else {
		fmt.Print("\r" + pad(s, width))
	}
}

// bar draws a progress bar n cells wide, filled with the cyan-to-violet gradient.
func bar(frac float64, n int) string {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	full := int(frac * float64(n))
	if !colorOK {
		return "[" + strings.Repeat("#", full) + strings.Repeat(".", n-full) + "]"
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i < full {
			b.WriteString(fg(mix(pAccent, pViolet, float64(i)/float64(n))) + "█")
		} else {
			b.WriteString(fg(pLine) + "░")
		}
	}
	return b.String() + reset
}

// swatch is the colour to show for one of larp's panel colours.
func swatch(name string) rgb {
	return map[string]rgb{
		"black": {40, 40, 44}, "plum": {142, 69, 133}, "graphite": {90, 94, 102}, "navy": {40, 60, 140},
		"petrol": {0, 110, 120}, "forest": {34, 110, 60}, "wine": {130, 30, 50}, "violet": {150, 80, 255},
		"brown": {120, 80, 50}, "midnight": {30, 40, 90},
	}[name]
}
