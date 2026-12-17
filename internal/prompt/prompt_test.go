package prompt_test

import (
	"testing"

	"github.com/layerai/orc-plugin-fal/internal/prompt"
)

func TestCompose(t *testing.T) {
	yeti := prompt.Entity{Name: "yeti", Type: "character", Prompt: "a white yeti with two curled horns"}
	frostfall := prompt.Entity{Name: "frostfall", Type: "brand", Palette: []string{"#1B3A5C", "#E8F1F8"}}

	cases := map[string]struct {
		asset    string
		entities []prompt.Entity
		want     string
	}{
		"asset only":  {"the yeti at the festival gate", nil, "the yeti at the festival gate"},
		"a character": {"the yeti at the festival gate.", []prompt.Entity{yeti}, "the yeti at the festival gate. a white yeti with two curled horns"},
		"a brand after the characters": {
			"key art", []prompt.Entity{frostfall, yeti},
			"key art. a white yeti with two curled horns. frostfall brand colors: #1B3A5C, #E8F1F8",
		},
		"no asset prompt":      {"", []prompt.Entity{yeti}, "a white yeti with two curled horns"},
		"repeated description": {"A white yeti with two curled horns, at night", []prompt.Entity{yeti}, "A white yeti with two curled horns, at night"},
		"palette of a prop":    {"", []prompt.Entity{{Name: "lantern", Type: "prop", Palette: []string{"#F2B33D"}}}, "lantern colors: #F2B33D"},
		"nothing":              {"", nil, ""},
	}

	for name, c := range cases {
		if got := prompt.Compose(c.asset, c.entities); got != c.want {
			t.Errorf("%s: Compose = %q, want %q", name, got, c.want)
		}
	}
}

func TestNodeName(t *testing.T) {
	for node, want := range map[string]string{
		"entity.yeti":       "yeti",
		"asset.vo[de]":      "vo",
		"feed.trends#8a1f":  "trends",
		"material.gameplay": "gameplay",
		"no-dot":            "no-dot",
	} {
		if got := prompt.NodeName(node); got != want {
			t.Errorf("NodeName(%q) = %q, want %q", node, got, want)
		}
	}
}
