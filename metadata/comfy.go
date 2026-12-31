package metadata

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

type inputs map[string]json.RawMessage
type node struct {
	Class  string `json:"class_type"`
	Inputs inputs `json:"inputs"`
	Meta   struct {
		Title string `json:"title"`
	} `json:"_meta"`
}
type graph map[string]node

// Keep each input as JSON until we know whether it is a link or a literal.
// In particular, a seed must never pass through a float64.
func readGraph(data []byte, m *Metadata) error {
	if !json.Valid(data) {
		return errors.New("invalid graph JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return errors.New("expected graph object")
	}
	g := make(graph)
	var ids []string
	for dec.More() {
		if len(ids) >= 16384 {
			return ErrTooLarge
		}
		key, err := dec.Token()
		if err != nil {
			return err
		}
		var n node
		if err := dec.Decode(&n); err != nil {
			return err
		}
		id := key.(string)
		if _, exists := g[id]; exists {
			return errors.New("duplicate graph node ID")
		}
		g[id] = n
		ids = append(ids, id)
	}
	// Prefer the smallest numeric node ID among equivalent samplers. Go map
	// iteration order must not change search results between indexing runs.
	slices.SortFunc(ids, func(a, b string) int {
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		return strings.Compare(a, b)
	})
	var sampler inputs
	score := 0
	for _, id := range ids {
		n := g[id]
		if rank := samplerRank(n); rank > score {
			score, sampler = rank, n.Inputs
		}
	}
	m.Prompt = g.resolve(sampler.first("positive", "guider"), "positive", "conditioning", "conditioning_1", "conditioning_2", "text", "text_g", "text_l", "string", "value")
	m.NegativePrompt = g.resolve(sampler.first("negative", "guider"), "negative", "conditioning", "conditioning_1", "conditioning_2", "text", "text_g", "text_l", "string", "value")
	m.Model = g.resolve(sampler.first("model", "guider"), "ckpt_name", "unet_name", "model_name", "model", "value")
	m.Sampler = g.resolve(sampler.first("sampler_name", "sampler"), "sampler_name", "value")
	m.Seed = parseSeed(g.resolve(sampler.first("seed", "noise_seed", "noise"), "noise_seed", "seed", "value"))
	// Partial exports may omit the sampler. Recover unambiguous local fields
	// without doing a separate graph traversal for every disconnected node.
	for _, id := range ids {
		n := g[id]
		if m.Model == "" {
			m.Model = literal(n.Inputs.first("ckpt_name", "unet_name"))
		}
		if (m.Prompt == "" || m.NegativePrompt == "") && strings.Contains(strings.ToLower(n.Class), "textencode") {
			text := literal(n.Inputs.first("text", "text_g", "text_l"))
			if strings.Contains(strings.ToLower(n.Meta.Title), "negative") {
				if m.NegativePrompt == "" && sampler.first("negative", "guider") == nil {
					m.NegativePrompt = text
				}
			} else if m.Prompt == "" && sampler.first("positive", "guider") == nil {
				m.Prompt = text
			}
		}
	}
	return nil
}

func samplerRank(n node) int {
	if n.Inputs == nil {
		return 0
	}
	switch strings.ToLower(n.Class) {
	case "ksampler", "ksampleradvanced", "samplercustom", "samplercustomadvanced":
		return 3
	}
	if n.Inputs.first("positive", "negative") != nil && n.Inputs.first("sampler_name", "seed", "noise_seed") != nil {
		return 2
	}
	if n.Inputs["sampler_name"] != nil {
		return 1
	}
	return 0
}

func (in inputs) first(keys ...string) json.RawMessage {
	for _, k := range keys {
		if value := in[k]; value != nil {
			return value
		}
	}
	return nil
}

func literal(v json.RawMessage) string {
	if len(v) == 0 {
		return ""
	}
	if v[0] == '"' {
		var s string
		if json.Unmarshal(v, &s) == nil {
			return s
		}
	} else if v[0] >= '0' && v[0] <= '9' {
		return string(v)
	}
	return ""
}

// ComfyUI links are [sourceNodeID, outputSlot]. Follow only fields relevant
// to the requested setting. The visited set bounds cycles and shared subgraphs.
func (g graph) resolve(start json.RawMessage, keys ...string) string {
	seen := make(map[string]bool)
	queue := []json.RawMessage{start}
	for len(queue) > 0 {
		v := queue[0]
		queue = queue[1:]
		if len(v) == 0 {
			continue
		}
		if v[0] != '[' {
			if s := literal(v); s != "" {
				return s
			}
			continue
		}
		var link [2]json.RawMessage
		if err := json.Unmarshal(v, &link); err != nil || link[1] == nil {
			continue
		}
		id := literal(link[0])
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		in := g[id].Inputs
		for _, key := range keys {
			if next := in[key]; next != nil {
				queue = append(queue, next)
			}
		}
	}
	return ""
}
