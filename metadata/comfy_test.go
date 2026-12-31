package metadata

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestComfyGraph(t *testing.T) {
	const graph = `{
      "1":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"unused"}},
      "2":{"class_type":"CLIPTextEncode","inputs":{"text":"unconnected"}},
      "3":{"class_type":"KSamplerAdvanced","inputs":{
        "model":["4",0],"positive":["7",0],"negative":[6,0],
        "noise_seed":18446744073709551615,"sampler_name":"dpmpp_2m"
      }},
      "4":{"class_type":"LoraLoader","inputs":{"model":["5",0]}},
      "5":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"demo.safetensors"}},
      "6":{"class_type":"CLIPTextEncode","inputs":{"text":"fog"}},
      "7":{"class_type":"ConditioningSetArea","inputs":{"conditioning":["8",0]}},
      "8":{"class_type":"CLIPTextEncode","inputs":{"text":"海边的灯塔"}},
      "10":{"class_type":"KSampler","inputs":{"seed":5,"positive":["2",0]}}
    }`
	const workflow = `{"nodes":[{"id":3,"type":"KSamplerAdvanced"}],"extra":{"seed":18446744073709551615}}`
	m := parseFixture(t,
		international(t, "prompt", graph, true),
		chunk("tEXt", []byte("workflow\x00"+workflow)),
		chunk("tEXt", []byte("parameters\x00alternate\nSteps: 20, Seed: 2, Model: other")),
	)
	if m.Prompt != "海边的灯塔" || m.NegativePrompt != "fog" || m.Model != "demo.safetensors" || m.Sampler != "dpmpp_2m" || m.Seed == nil || *m.Seed != ^uint64(0) {
		t.Fatalf("incorrect graph fields: %+v", m)
	}
	if string(m.Workflow) != workflow || string(m.PromptGraph) != graph {
		t.Fatal("original JSON not preserved")
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"seed":18446744073709551615`, `"negative_prompt":"fog"`, `"workflow":{`, `"prompt_graph":{`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing JSON field %s", want)
		}
	}
}

func TestLinkedCustomSampler(t *testing.T) {
	const graph = `{
        "1":{"class_type":"RandomNoise","inputs":{"noise_seed":"9007199254740993"}},
        "2":{"class_type":"KSamplerSelect","inputs":{"sampler_name":"euler"}},
        "3":{"class_type":"CFGGuider","inputs":{"model":["4",0],"positive":["5",0],"negative":"distracting lights"}},
        "4":{"class_type":"UNETLoader","inputs":{"unet_name":"example.gguf"}},
        "5":{"class_type":"CLIPTextEncode","inputs":{"text":["6",0]}},
        "6":{"class_type":"PrimitiveNode","inputs":{"value":"lit street"}},
        "7":{"class_type":"SamplerCustomAdvanced","inputs":{"noise":["1",0],"sampler":["2",0],"guider":["3",0]}}
    }`
	m := parseFixture(t, international(t, "prompt", graph, false))
	if m.Prompt != "lit street" || m.NegativePrompt != "distracting lights" || m.Seed == nil || *m.Seed != 9007199254740993 || m.Sampler != "euler" || m.Model != "example.gguf" {
		t.Fatalf("unexpected metadata: %+v", m)
	}
}

func TestCyclicGraph(t *testing.T) {
	const graph = `{
        "a":{"class_type":"KSampler","inputs":{"positive":["b",0],"negative":["missing",0],"seed":42}},
        "b":{"class_type":"ConditioningCombine","inputs":{"conditioning_1":["b",0],"conditioning_2":["c",0]}},
        "c":{"class_type":"CLIPTextEncode","inputs":{"text":"after cycle"}}
    }`
	m := parseFixture(t, chunk("tEXt", []byte("prompt\x00"+graph)))
	if m.Prompt != "after cycle" || m.NegativePrompt != "" || m.Seed == nil || *m.Seed != 42 {
		t.Fatalf("unexpected metadata: %+v", m)
	}
}

func TestPartialGraph(t *testing.T) {
	const graph = `{
        "1":{"class_type":"CLIPTextEncode","_meta":{"title":"Negative Prompt"},"inputs":{"text":"snow"}},
        "2":{"class_type":"CLIPTextEncode","inputs":{"text":"heat"}},
        "3":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"base"}}
    }`
	m := parseFixture(t, chunk("tEXt", []byte("prompt\x00"+graph)))
	if m.Prompt != "heat" || m.NegativePrompt != "snow" || m.Model != "base" || m.Seed != nil {
		t.Fatalf("unexpected metadata: %+v", m)
	}
}
