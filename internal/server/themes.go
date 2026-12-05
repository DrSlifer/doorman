package server

import (
	"html/template"
	"sort"
	"strings"
)

// Theme is a fixed colour palette for the gate page.
type Theme struct {
	ID   string
	Name string
	Vars map[string]string
}

// CSS returns the theme as a :root block of custom properties.
func (t Theme) CSS() template.CSS {
	keys := make([]string, 0, len(t.Vars))
	for k := range t.Vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(":root{")
	for _, k := range keys {
		b.WriteString("--" + k + ":" + t.Vars[k] + ";")
	}
	b.WriteString("}")
	return template.CSS(b.String())
}

var themes = map[string]Theme{
	"midnight": {
		ID:   "midnight",
		Name: "Midnight",
		Vars: map[string]string{
			"bg":               "#0b0f1a",
			"bg-glow":          "#1e1b4b",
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
		},
	},
	"slate": {
		ID:   "slate",
		Name: "Slate",
		Vars: map[string]string{
			"bg":               "#1c2026",
			"bg-glow":          "#262c35",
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
		},
	},
	"paper": {
		ID:   "paper",
		Name: "Paper",
		Vars: map[string]string{
			"bg":               "#f4efe6",
			"bg-glow":          "#ebe2d2",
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
