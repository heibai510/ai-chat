import asyncio
import logging
from collections import deque
from concurrent.futures import ThreadPoolExecutor
from dataclasses import asdict, dataclass
from time import perf_counter

from metrics import BucketStats

log = logging.getLogger("uvicorn.error")


@dataclass
class Job:
    features: dict
    length: int
    queued_at: float
    future: asyncio.Future


class Scheduler:
    """队列和计数只由事件循环操作，唯一推理线程只接收选好的批次。"""

    def __init__(self, config, encoder):
        self.config = config
        self.encoder = encoder
        self.queues = [deque() for _ in config.buckets]
        self.stats = [BucketStats() for _ in config.buckets]
        self.cursor = 0
        self.rejected = 0
        self.ready = asyncio.Event()
        self.executor = ThreadPoolExecutor(max_workers=1, thread_name_prefix="embedding")
        self.closed = False
        self.worker = asyncio.create_task(self._run())

    def snapshot(self):
        return {
            "rejected_requests": self.rejected,
            "buckets": {
                b.name: dict(asdict(s), waiting=len(q))
                for b, s, q in zip(self.config.buckets, self.stats, self.queues)
            },
        }

    def _prune(self):
        for i, q in enumerate(self.queues):
            if any(j.future.cancelled() for j in q):
                live = deque(j for j in q if not j.future.cancelled())
                self.stats[i].cancelled += len(q) - len(live)
                self.queues[i] = live

    def submit(self, texts):
        # 整个请求原子入队，超出容量时一条也不接收。
        self._prune()
        if self.closed or sum(map(len, self.queues)) + len(texts) > self.config.max_queue_size:
            self.rejected += 1
            raise asyncio.QueueFull
        loop = asyncio.get_running_loop()
        pending = []
        for text in texts:
            start = perf_counter()
            features = self.encoder.prepare(text)
            length = features["input_ids"].shape[1]
            index = next(i for i, b in enumerate(self.config.buckets) if length <= b.max_tokens)
            self.stats[index].prepare_ms += (perf_counter() - start) * 1000
            pending.append((index, Job(features, length, perf_counter(), loop.create_future())))
        for i, job in pending:
            self.queues[i].append(job)
        self.ready.set()
        return [job.future for _, job in pending]

    def _take(self):
        self._prune()
        for _ in self.queues:
            index = self.cursor
            self.cursor = (index + 1) % len(self.queues)
            q = self.queues[index]
            if q:
                size = min(len(q), self.config.buckets[index].max_batch_size)
                return index, [q.popleft() for _ in range(size)]
        return None

    async def _run(self):
        loop = asyncio.get_running_loop()
        while True:
            await self.ready.wait()
            batch = self._take()
            if batch is None:
                if self.closed:
                    return
                self.ready.clear()
                continue
            index, jobs = batch
            stats = self.stats[index]
            start = perf_counter()
            stats.calls += 1
            stats.texts += len(jobs)
            stats.tokens += sum(j.length for j in jobs)
            stats.slots += max(j.length for j in jobs) * len(jobs)
            stats.wait_ms += sum((start - j.queued_at) * 1000 for j in jobs)
            try:
                vectors = await loop.run_in_executor(
                    self.executor, self.encoder.forward, [j.features for j in jobs]
                )
                stats.model_ms += getattr(self.encoder, "last_model_ms", 0)
                stats.post_ms += getattr(self.encoder, "last_post_ms", 0)
                if len(vectors) != len(jobs) or any(len(v) != 512 for v in vectors):
                    raise ValueError("模型输出维度错误")
                for job, vector in zip(jobs, vectors):
                    if not job.future.done():
                        job.future.set_result(vector)
            except Exception:
                stats.failed_batches += 1
                log.exception("批量推理失败")
                for job in jobs:
                    if not job.future.done():
                        job.future.set_exception(RuntimeError("推理失败"))
            finally:
                stats.inference_ms += (perf_counter() - start) * 1000

    async def close(self):
        self.closed = True
        self.ready.set()
        await self.worker
        self.executor.shutdown()
