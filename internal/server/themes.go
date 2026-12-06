package server

import (
	"html/template"
	"sort"
	"strings"
)

// Theme is a fixed colour palette, used by the gate page and the admin UI.
type Theme struct {
	ID     string
	Name   string
	Scheme string // "dark" or "light": colours form controls and scrollbars to match
	Vars   map[string]string
}

// CSS returns the theme as a :root block of custom properties.
func (t Theme) CSS() template.CSS {
	keys := make([]string, 0, len(t.Vars))
	for k := range t.Vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(":root{color-scheme:" + t.Scheme + ";")
	for _, k := range keys {
		b.WriteString("--" + k + ":" + t.Vars[k] + ";")
	}
	b.WriteString("}")
	return template.CSS(b.String())
}

var themes = map[string]Theme{
	"midnight": {
		ID:     "midnight",
		Name:   "Midnight",
		Scheme: "dark",
		Vars: map[string]string{
			"bg":               "#0b0f1a",
			"surface":          "#141a2a",
			"border":           "#262f47",
			"text":             "#e5e7eb",
			"muted":            "#9ca3af",
			"accent":           "#6366f1",
			"accent-text":      "#ffffff",
			"info-bg":          "#172036",
			"info-border":      "#3b4a75",
			"info-text":        "#a5b4fc",
			"important-bg":     "#2a2112",
			"important-border": "#a16207",
			"important-text":   "#fcd34d",
			"urgent-bg":        "#2c1418",
			"urgent-border":    "#b91c1c",
			"urgent-text":      "#fca5a5",
			"link":             "#a5b4fc",
			// admin UI only
			"surface-2":    "#1c2338",
			"accent-hover": "#7c7ff5",
			"ok-bg":        "#13291c",
			"ok-border":    "#15803d",
			"ok-text":      "#86efac",
		},
	},
	"slate": {
		ID:     "slate",
		Name:   "Slate",
		Scheme: "dark",
		Vars: map[string]string{
			"bg":               "#1c2026",
			"surface":          "#262b33",
			"border":           "#363d48",
			"text":             "#e6e9ed",
			"muted":            "#a0a8b3",
			"accent":           "#3b82f6",
			"accent-text":      "#ffffff",
			"info-bg":          "#1f2a3a",
			"info-border":      "#3b5b8c",
			"info-text":        "#93c5fd",
			"important-bg":     "#30291a",
			"important-border": "#b7791f",
			"important-text":   "#fbd38d",
			"urgent-bg":        "#33201f",
			"urgent-border":    "#c53030",
			"urgent-text":      "#feb2b2",
			"link":             "#93c5fd",
			// admin UI only
			"surface-2":    "#2f3540",
			"accent-hover": "#60a5fa",
			"ok-bg":        "#1d2f24",
			"ok-border":    "#2f855a",
			"ok-text":      "#9ae6b4",
		},
	},
	"paper": {
		ID:     "paper",
		Name:   "Paper",
		Scheme: "light",
		Vars: map[string]string{
			"bg":               "#f4efe6",
			"surface":          "#fffdf8",
			"border":           "#e2d7c3",
			"text":             "#2b2620",
			"muted":            "#6f6658",
			"accent":           "#b45309",
			"accent-text":      "#ffffff",
			"info-bg":          "#f3efe7",
			"info-border":      "#c9bba3",
			"info-text":        "#5c5446",
			"important-bg":     "#fdf3dc",
			"important-border": "#d69e2e",
			"important-text":   "#8a5a00",
			"urgent-bg":        "#fde8e6",
			"urgent-border":    "#d9534f",
			"urgent-text":      "#a12a22",
			"link":             "#9a4708",
			// admin UI only
			"surface-2":    "#f3ecdf",
			"accent-hover": "#92400e",
			"ok-bg":        "#e7f4e4",
			"ok-border":    "#4f9d5d",
			"ok-text":      "#276333",
		},
	},
}

// themeList returns the themes in display order.
func themeList() []Theme {
	return []Theme{themes["midnight"], themes["slate"], themes["paper"]}
}

func labelText(label string) string {
	switch label {
	case "important":
		return "Important"
	case "urgent":
		return "Urgent"
	default:
		return "Info"
	}
}
