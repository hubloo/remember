// Package onnx runs the embedding model inside the server, on ONNX Runtime, without cgo and with
// nothing to install: the server fetches the model and the runtime once into its downloads folder,
// each checked against its pin (internal/download), and loads them in the background from its
// start. Until they are loaded the embedder is not ready, and the search uses the words alone;
// once loaded, they stay loaded until the server stops. Verify tells the doctor whether they are in
// place, reading alone: each file by its size, and by its checksum too when it is cheap to hash.
//
// # The model
//
// bge-m3 (BAAI/bge-m3), its dense vector of 1024 values, in the ONNX export of its own repository,
// pinned to one revision: model.onnx and its weights in model.onnx_data, in full precision (fp32).
// With the runtime, that is about 2.5 GB to download and 2.3 GB kept, and 1.6 GB resident once
// loaded, as the end-to-end test measures it. The int8 export is four times smaller, but its vectors stray too far from those of
// fp32 for the search: a cosine of 0.991 to them, and 84 % of the same eight best results. CoreML
// refuses the dynamic shapes of the graph, so ONNX Runtime runs it on the CPU.
//
// A text keeps its first 256 tokens, </s> last: what the memory embeds is shorter, and the time
// of a batch grows with its longest text. Texts are embedded by batches of 16, sorted by length so
// that a batch pads little, one batch at a time over the threads of the session; the vector of a
// text is the sentence_embedding output of the graph, L2-normalized in float32. bge-m3 gives a
// query no instruction of its own: a query is embedded as a document.
//
// # The runtime
//
// ONNX Runtime 1.32.0, the official build for macOS on Apple silicon, from its NuGet package
// (Microsoft.ML.OnnxRuntime), its releases on GitHub serving none. Only darwin/arm64 is pinned: on
// another platform the server runs, the embedder says why it never gets ready, and the search uses
// the words alone.
//
// The binding is onnxruntime-purego, which calls the C API of the runtime through purego. A binding
// of our own would be a table of the functions of the API, kept by hand, where a wrong index calls
// another function without a word; that of onnxruntime-purego is generated from the header of each
// version of the API. It stays behind session, the one file only the real runtime exercises.
//
// # The tokenizer
//
// The tokenizer is our own, without cgo, since the binding has none: it reads the tokenizer.json
// of the model and gives the ids transformers' AutoTokenizer gives, which are not those of the
// file taken literally (the whitespace next to the special tokens, a lone ▁ at the end of a
// text): its added tokens, the precompiled charsmap of SentencePiece, a split on whitespace,
// Metaspace and Unigram. Its testdata holds the ids AutoTokenizer gives to a few hundred made-up
// texts, which it matches exactly.
//
// # Threads
//
// Settings.Threads sets how many threads embed a batch, DefaultThreads without it. colony run
// embedding:e2e runs the real model, from its downloads to its vectors, which it compares with
// those of PyTorch, and measures its speed and memory; -e2e.threads sets its threads.
package onnx
