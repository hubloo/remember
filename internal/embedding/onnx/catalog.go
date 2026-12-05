package onnx

import (
	"maps"
	"slices"

	"github.com/hubloo/remember/internal/download"
)

// model is an embedding model the server knows, each of its files pinned.
type model struct {
	name      string
	dimension int
	// maxTokens bounds the tokens of a text, its special tokens among them: the rest of a longer
	// text is left out.
	maxTokens int
	// padID is the token that fills a text shorter than the others of its batch.
	padID int64
	// output is the output of the graph that holds the vector of each text.
	output string
	// graph is the ONNX file of the model; weights the external data it names, next to it; tokenizer
	// its tokenizer.json.
	graph, weights, tokenizer download.Artifact
}

// files lists the artifacts of m, the graph last: the files it names must be next to it first.
func (m model) files() []download.Artifact {
	return []download.Artifact{m.tokenizer, m.weights, m.graph}
}

// bgeM3Revision is the commit of BAAI/bge-m3 on Hugging Face its files are fetched at. Another
// revision or another precision gives other vectors, under a name of its own (bge-m3-int8, say):
// each vector keeps the name of its model, and only a new name makes the server embed everything
// again (docs/conventions/config.md).
const bgeM3Revision = "5617a9f61b028005a4858fdac845db406aefb181"

// huggingFace returns the address of a file of a repository of Hugging Face at a revision.
func huggingFace(repository, revision, file string) string {
	return "https://huggingface.co/" + repository + "/resolve/" + revision + "/" + file
}

// models are the models the server knows, by name.
var models = map[string]model{
	// bge-m3 in full precision, as BAAI exported it to ONNX: its dense vector, of 1024 values.
	"bge-m3": {
		name:      "bge-m3",
		dimension: 1024,
		maxTokens: 256,
		padID:     1,
		output:    "sentence_embedding",
		graph: download.Artifact{
			Path: "bge-m3/" + bgeM3Revision + "/model.onnx",
			URL:  huggingFace("BAAI/bge-m3", bgeM3Revision, "onnx/model.onnx"),
			Pin:  download.Pin{Size: 724923, SHA256: "f84251230831afb359ab26d9fd37d5936d4d9bb5d1d5410e66442f630f24435b"},
		},
		weights: download.Artifact{
			Path: "bge-m3/" + bgeM3Revision + "/model.onnx_data",
			URL:  huggingFace("BAAI/bge-m3", bgeM3Revision, "onnx/model.onnx_data"),
			Pin:  download.Pin{Size: 2266820608, SHA256: "1eebfb28493f67bba03ce0ef64bfdc7fc5a3bd9d7493f818bb1d78cd798416b4"},
		},
		tokenizer: download.Artifact{
			Path: "bge-m3/" + bgeM3Revision + "/tokenizer.json",
			URL:  huggingFace("BAAI/bge-m3", bgeM3Revision, "onnx/tokenizer.json"),
			Pin:  download.Pin{Size: 17082821, SHA256: "6710678b12670bc442b99edc952c4d996ae309a7020c1fa0096dd245c2faf790"},
		},
	},
}

// modelNames lists the names of the models the server knows, sorted.
func modelNames() []string {
	return slices.Sorted(maps.Keys(models))
}

// RuntimeVersion is the version of ONNX Runtime the models run on.
const RuntimeVersion = "1.32.0"

// runtimePackage is the NuGet package of ONNX Runtime that holds its library for each platform:
// Microsoft publishes its official builds there.
var runtimePackage = struct {
	url string
	pin download.Pin
}{
	url: "https://api.nuget.org/v3-flatcontainer/microsoft.ml.onnxruntime/" + RuntimeVersion + "/microsoft.ml.onnxruntime." + RuntimeVersion + ".nupkg",
	pin: download.Pin{Size: 184391411, SHA256: "a9150bc2992cbbb6722070da9910e1ffa989a8bfc67bdd5bb8e745ca755641db"},
}

// runtimes are the libraries of ONNX Runtime by platform (GOOS/GOARCH): those the server runs on.
var runtimes = map[string]download.Artifact{
	"darwin/arm64": {
		Path: "onnxruntime/" + RuntimeVersion + "/darwin-arm64/libonnxruntime.dylib",
		URL:  runtimePackage.url,
		Pin:  download.Pin{Size: 47622768, SHA256: "21ff304871400e846a30c8a1165d15173add56598afb45f98227e2dfc716a497"},
		Zip:  &download.Zip{Pin: runtimePackage.pin, Entry: "runtimes/osx-arm64/native/libonnxruntime.dylib"},
	},
}

// platforms lists the platforms of runtimes, sorted.
func platforms() []string {
	return slices.Sorted(maps.Keys(runtimes))
}
