from pathlib import Path
from typing import Literal

import yaml
from pydantic import BaseModel, ConfigDict, Field, PositiveInt, model_validator


class StrictConfig(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True)


class Model(StrictConfig):
    backend: Literal["torch", "onnx"] = "torch"
    onnx_path: str = Field(default="/models/bge-small-zh-v1.5-onnx", min_length=1)
    path: str = Field(min_length=1)
    device: Literal["cpu"]
    cpu_threads: PositiveInt


class RequestLimits(StrictConfig):
    max_text_bytes: PositiveInt
    max_texts_per_request: int = Field(ge=1, le=32)


class Bucket(StrictConfig):
    name: str = Field(min_length=1)
    max_tokens: PositiveInt
    max_batch_size: int = Field(ge=1, le=32)


class Batching(StrictConfig):
    enabled: bool
    scheduler: Literal["round_robin"]
    max_queue_size: PositiveInt
    buckets: list[Bucket] = Field(min_length=1)

    @model_validator(mode="after")
    def check_buckets(self):
        limits = [b.max_tokens for b in self.buckets]
        if limits != sorted(set(limits)) or limits[-1] != 512:
            raise ValueError("分桶边界必须严格递增，最后一个上限必须为 512")
        if len({b.name for b in self.buckets}) != len(limits):
            raise ValueError("分桶名称不得重复")
        return self


class Settings(StrictConfig):
    model: Model
    request: RequestLimits
    batching: Batching


def load_config():
    path = Path(__file__).with_name("config.yaml")
    return Settings.model_validate(yaml.safe_load(path.read_text(encoding="utf-8")))
