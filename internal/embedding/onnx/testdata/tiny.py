"""Writes tiny.onnx, the model the tests of the binding run: a stand-in of bge-m3 of 8 values.

It takes input_ids and attention_mask (int64, batch x sequence), looks each id modulo 64 up in a
table of 64 rows of 8 values, and gives token_embeddings, the rows, and sentence_embedding, the
mean of the rows of the tokens the mask keeps: padding a text changes nothing of its vector.

    python -I tiny.py tiny.onnx   # with the onnx and numpy packages
"""
import sys

import numpy as np
import onnx
from onnx import TensorProto, helper, numpy_helper

ROWS, DIM = 64, 8
table = np.random.default_rng(20261205).standard_normal((ROWS, DIM)).astype(np.float32)

nodes = [
    helper.make_node("Mod", ["input_ids", "rows"], ["row"]),
    helper.make_node("Gather", ["table", "row"], ["token_embeddings"]),
    helper.make_node("Cast", ["attention_mask"], ["mask"], to=TensorProto.FLOAT),
    helper.make_node("Unsqueeze", ["mask", "last"], ["mask3"]),
    helper.make_node("Mul", ["token_embeddings", "mask3"], ["kept"]),
    helper.make_node("ReduceSum", ["kept", "sequence"], ["sum"], keepdims=0),
    helper.make_node("ReduceSum", ["mask3", "sequence"], ["count"], keepdims=0),
    helper.make_node("Div", ["sum", "count"], ["sentence_embedding"]),
]
graph = helper.make_graph(
    nodes,
    "tiny",
    [
        helper.make_tensor_value_info("input_ids", TensorProto.INT64, ["batch", "sequence"]),
        helper.make_tensor_value_info("attention_mask", TensorProto.INT64, ["batch", "sequence"]),
    ],
    [
        helper.make_tensor_value_info("token_embeddings", TensorProto.FLOAT, ["batch", "sequence", DIM]),
        helper.make_tensor_value_info("sentence_embedding", TensorProto.FLOAT, ["batch", DIM]),
    ],
    [
        numpy_helper.from_array(table, "table"),
        numpy_helper.from_array(np.array(ROWS, dtype=np.int64), "rows"),
        numpy_helper.from_array(np.array([2], dtype=np.int64), "last"),
        numpy_helper.from_array(np.array([1], dtype=np.int64), "sequence"),
    ],
)
model = helper.make_model(graph, opset_imports=[helper.make_opsetid("", 13)], producer_name="remember")
model.ir_version = 8
onnx.checker.check_model(model, full_check=True)
onnx.save(model, sys.argv[1])
