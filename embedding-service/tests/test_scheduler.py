import asyncio
from types import SimpleNamespace
import unittest

from config import load_config, Settings
from scheduler import Scheduler


class Stub:
    def __init__(self):
        self.prepared = []
        self.calls = []

    def prepare(self, n):
        self.prepared.append(n)
        return {"input_ids": SimpleNamespace(shape=(1, n))}

    def forward(self, features):
        items = [x["input_ids"].shape[1] for x in features]
        self.calls.append(items)
        if 13 in items:
            raise ValueError("deliberate failure")
        return [[i] * 512 for i in items]


class SchedulerTest(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.stub = Stub()
        self.s = Scheduler(load_config().batching, self.stub)
        self.addAsyncCleanup(self.s.close)

    async def test_round_robin_and_order(self):
        lengths = [1, 65, 2, 129, 64, 128, 4, 5, 80, 512]
        results = await asyncio.gather(*self.s.submit(lengths))
        self.assertEqual([v[0] for v in results], lengths)
        self.assertEqual(self.stub.prepared, lengths)
        self.assertEqual(self.stub.calls, [[1, 2, 64, 4], [65, 128], [129], [5], [80], [512]])

    async def test_full_cancel_and_skip(self):
        jobs = self.s.submit([11] * 32) + self.s.submit([12] * 32)
        with self.assertRaises(asyncio.QueueFull):
            self.s.submit([99])
        for f in jobs:
            f.cancel()
        result = await asyncio.gather(*self.s.submit([400]))
        self.assertEqual(result[0][0], 400)
        self.assertEqual(self.stub.calls, [[400]])
        self.assertEqual(self.s.stats[0].cancelled, 64)

    async def test_atomic_rejection(self):
        jobs = self.s.submit([10] * 32) + self.s.submit([9] * 31)
        with self.assertRaises(asyncio.QueueFull):
            self.s.submit([60, 70])
        self.assertEqual(sum(map(len, self.s.queues)), 63)
        await asyncio.gather(*jobs)

    async def test_failed_batch_isolated(self):
        with self.assertLogs("uvicorn.error", level="ERROR"):
            first, second = await asyncio.gather(*self.s.submit([13, 70]), return_exceptions=True)
        self.assertIsInstance(first, RuntimeError)
        self.assertEqual(second[0], 70)
        self.assertFalse(self.s.worker.done())

    def test_config_boundaries(self):
        settings = load_config().model_dump()
        settings["batching"]["buckets"][1]["max_tokens"] = 64
        with self.assertRaises(ValueError):
            Settings.model_validate(settings)
