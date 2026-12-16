from time import perf_counter

import torch
from sentence_transformers import SentenceTransformer

MODEL_NAME = "BAAI/bge-small-zh-v1.5"
DIMENSION = 512


class Encoder:
    def __init__(self, config):
        torch.set_num_threads(config.cpu_threads)
        self.model = SentenceTransformer(config.path, device=config.device)
        if config.backend == "onnx":
            from onnx_backbone import OnnxBackbone

            transformer = self.model[0]
            transformer.model = OnnxBackbone(config, transformer.model.config)
        self.model.eval()
        if self.model.max_seq_length != 512 or self.model.tokenizer.padding_side != "right":
            raise ValueError("需要右侧填充、最大长度 512 的 BGE 模型")
        self.pad_id = self.model.tokenizer.pad_token_id

    def original(self, texts):
        return self.model.encode(
            texts, normalize_embeddings=True, convert_to_numpy=True,
            show_progress_bar=False,
        ).tolist()

    def prepare(self, text):
        # 使用与 encode 相同的分词、特殊符号和截断规则。
        return self.model.preprocess([text])

    @torch.inference_mode()
    def forward(self, items):
        width = max(x["input_ids"].shape[1] for x in items)
        features = {}
        for key, first in items[0].items():
            if not torch.is_tensor(first):
                features[key] = first  # 保留文本 modality
                continue
            pad = self.pad_id if key == "input_ids" else 0
            features[key] = torch.cat([
                torch.nn.functional.pad(x[key], (0, width - x[key].shape[1]), value=pad)
                for x in items
            ])
        model_start = perf_counter()
        embeddings = self.model(features)["sentence_embedding"]
        post_start = perf_counter()
        output = torch.nn.functional.normalize(embeddings, p=2, dim=1).tolist()
        self.last_model_ms = (post_start - model_start) * 1000
        self.last_post_ms = (perf_counter() - post_start) * 1000
        return output
