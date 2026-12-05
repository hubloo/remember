"""Writes the ids of tokenizer.jsonl: those the AutoTokenizer of transformers gives each of its
made-up texts, with the tokenizer of BAAI/bge-m3 at the revision the catalogue pins, truncated to
256 tokens as the embedder truncates them.

    python -I tokenizer.py <snapshot of BAAI/bge-m3> tokenizer.jsonl   # with transformers 5.26
"""
import json
import sys

from transformers import AutoTokenizer

snapshot, path = sys.argv[1], sys.argv[2]
with open(path, encoding="utf-8") as f:
    texts = [json.loads(line)["text"] for line in f]
tokenizer = AutoTokenizer.from_pretrained(snapshot)
with open(path, "w", encoding="utf-8") as f:
    for text in texts:
        ids = tokenizer(text, truncation=True, max_length=256)["input_ids"]
        f.write(json.dumps({"text": text, "ids": ids}, ensure_ascii=False) + "\n")
