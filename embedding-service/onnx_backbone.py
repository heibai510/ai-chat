"""Sentence Transformers 6.3 的 BGE 文本主干适配器。"""
from pathlib import Path

import onnxruntime as ort
import torch
from transformers.modeling_outputs import BaseModelOutput


class OnnxBackbone(torch.nn.Module):
    def __init__(self, config, bert_config):
        super().__init__()
        self.config = bert_config
        options = ort.SessionOptions()
        options.intra_op_num_threads = config.cpu_threads
        options.inter_op_num_threads = 1
        options.execution_mode = ort.ExecutionMode.ORT_SEQUENTIAL
        options.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL
        self.session = ort.InferenceSession(
            str(Path(config.onnx_path) / "model.onnx"),
            sess_options=options, providers=["CPUExecutionProvider"],
        )
        names = {arg.name for arg in self.session.get_inputs()}
        if names != {"input_ids", "attention_mask", "token_type_ids"}:
            raise ValueError(f"ONNX 输入不匹配 {names}")
        self.register_buffer("device_marker", torch.empty(0), persistent=False)

    def forward(self, input_ids, attention_mask, token_type_ids, **kwargs):
        features = {
            "input_ids": input_ids.numpy(),
            "attention_mask": attention_mask.numpy(),
            "token_type_ids": token_type_ids.numpy(),
        }
        hidden, = self.session.run(["last_hidden_state"], features)
        return BaseModelOutput(last_hidden_state=torch.from_numpy(hidden))
