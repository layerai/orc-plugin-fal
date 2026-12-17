// Package prompt composes one text prompt from an asset's prompt and the
// entities it uses. Nothing here is specific to fal: any generator whose
// models take a single prompt can use it.
package prompt

import (
	"strings"
)

// Entity is what an entity input contributes: its name (from its node,
// entity.yeti), type, prompt and palette.
type Entity struct {
	Name    string
	Type    string
	Prompt  string
	Palette []string
}

// Compose joins the asset's prompt with what each entity says about itself,
// in order: a character's or prop's description, then a brand's colors. Empty
// parts are skipped, and a part already in the prompt is not repeated.
func Compose(asset string, entities []Entity) string {
	parts := []string{}
	add := func(part string) {
		part = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(part), "."))
		if part == "" {
			return
		}
		for _, have := range parts {
			if strings.Contains(strings.ToLower(have), strings.ToLower(part)) {
				return
			}
		}
		parts = append(parts, part)
	}

	add(asset)
	for _, e := range entities {
		add(e.Prompt)
	}
	for _, e := range entities {
		if len(e.Palette) == 0 {
			continue
		}
		label := "Brand colors"
		if e.Name != "" && e.Type == "brand" {
			label = e.Name + " brand colors"
		} else if e.Name != "" {
			label = e.Name + " colors"
		}
		add(label + ": " + strings.Join(e.Palette, ", "))
	}

	return strings.Join(parts, ". ")
}

// NodeName returns the name in a node address: yeti for entity.yeti.
func NodeName(node string) string {
	_, name, ok := strings.Cut(node, ".")
	if !ok {
		return node
	}
	if i := strings.IndexAny(name, "[#"); i >= 0 {
		name = name[:i]
	}

	return name
}
