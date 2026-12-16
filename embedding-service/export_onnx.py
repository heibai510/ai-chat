"""离线导出 BGE 的 FP32 Transformer，保留原始分词、池化和归一化。"""
import argparse
from pathlib import Path
from tempfile import TemporaryDirectory

import onnx
import torch
from sentence_transformers import SentenceTransformer


class Backbone(torch.nn.Module):
    def __init__(self, bert):
        super().__init__()
        self.bert = bert

    def forward(self, input_ids, attention_mask, token_type_ids):
        return self.bert(input_ids=input_ids, attention_mask=attention_mask,
                         token_type_ids=token_type_ids, return_dict=True).last_hidden_state


def export(source, target):
    torch.set_num_threads(2)
    model = SentenceTransformer(str(source), device="cpu", local_files_only=True)
    bert = model[0].model
    bert.set_attn_implementation("eager")
    inputs = model.preprocess(["如何实现红黑树", "向量检索"])
    names = ["input_ids", "attention_mask", "token_type_ids"]
    outputs = ["last_hidden_state"]
    target.mkdir(parents=True, exist_ok=True)
    path = target / "model.onnx"
    if path.exists():
        raise FileExistsError(f"目标已存在，请使用新的输出目录 {path}")
    with TemporaryDirectory(dir=target) as tmp, torch.no_grad():
        temp = Path(tmp) / path.name
        torch.onnx.export(
            Backbone(bert).eval(), tuple(inputs[k] for k in names), str(temp),
            input_names=names, output_names=outputs, opset_version=18,
            dynamic_axes={k: {0: "batch", 1: "sequence"} for k in names + outputs},
            dynamo=False,
        )
        graph = onnx.load(temp)
        onnx.checker.check_model(graph)
        assert graph.graph.output[0].type.tensor_type.elem_type == onnx.TensorProto.FLOAT
        assert all(x.data_type != onnx.TensorProto.FLOAT16 for x in graph.graph.initializer)
        temp.rename(path)
    print(path, path.stat().st_size)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--source", type=Path, default=Path("/models/bge-small-zh-v1.5"))
    parser.add_argument("--target", type=Path, default=Path("/output/bge-small-zh-v1.5-onnx"))
    args = parser.parse_args()
    export(args.source, args.target)
