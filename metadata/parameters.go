package metadata

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

func extract(texts map[string]string) (Metadata, error) {
	var m Metadata
	if workflow := texts["workflow"]; workflow != "" {
		if !json.Valid([]byte(workflow)) {
			return Metadata{}, errors.New("invalid workflow JSON")
		}
		m.Workflow = json.RawMessage(workflow)
	}
	if prompt := strings.TrimSpace(texts["prompt"]); prompt != "" {
		if strings.HasPrefix(prompt, "{") {
			m.PromptGraph = json.RawMessage(texts["prompt"])
			if err := readGraph(m.PromptGraph, &m); err != nil {
				return Metadata{}, fmt.Errorf("ComfyUI prompt: %w", err)
			}
		} else {
			m.Prompt = prompt
		}
	}
	// Prefer linked ComfyUI settings when a PNG carries both formats.
	if parameters := texts["parameters"]; parameters != "" {
		readParameters(parameters, &m)
	}
	return m, nil
}

// readParameters handles the AUTOMATIC1111 infotext format. Read the settings
// separately so commas and line breaks in either prompt remain intact.
func readParameters(parameters string, m *Metadata) {
	text := strings.ReplaceAll(parameters, "\r\n", "\n")
	var settings string
	if i := strings.LastIndex(text, "\nSteps:"); i >= 0 {
		settings = text[i+1:]
		text = text[:i]
	} else if strings.HasPrefix(text, "Steps:") {
		settings, text = text, ""
	}
	positive, negative, found := strings.Cut(text, "\nNegative prompt:")
	if !found && strings.HasPrefix(text, "Negative prompt:") {
		positive, negative = "", strings.TrimPrefix(text, "Negative prompt:")
	}
	if m.Prompt == "" {
		m.Prompt = strings.TrimSpace(positive)
	}
	if m.NegativePrompt == "" {
		m.NegativePrompt = strings.TrimSpace(negative)
	}
	for field := range strings.SplitSeq(settings, ",") {
		name, value, ok := strings.Cut(field, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(name) {
		case "Seed":
			if m.Seed == nil {
				m.Seed = parseSeed(value)
			}
		case "Sampler":
			if m.Sampler == "" {
				m.Sampler = value
			}
		case "Model":
			if m.Model == "" {
				m.Model = value
			}
		}
	}
}

func parseSeed(value string) *uint64 {
	n, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return nil
	}
	return &n
}
