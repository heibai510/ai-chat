from dataclasses import dataclass


@dataclass
class BucketStats:
    calls: int = 0
    texts: int = 0
    wait_ms: float = 0
    inference_ms: float = 0
    prepare_ms: float = 0
    model_ms: float = 0
    post_ms: float = 0
    tokens: int = 0
    slots: int = 0
    failed_batches: int = 0
    cancelled: int = 0
