# Embedding 分桶轮询验证

## 配置与行为

在 embedding-service/config.yaml 设置 model、request 和 batching。Compose 挂载到 /app/config.yaml。调度设置在进程启动时读取。使用单个 Uvicorn worker 和一个模型实例。已知 PyTorch 使用 2 个计算线程。改动配置后用 docker compose up -d --force-recreate --no-deps --no-build embedding-service 重新读取，特别是编辑器替换了绑定文件的情况。将 batching.enabled 改为 false 即可切回按 HTTP 请求串行调用原始 encode。

开启时每条文本执行一次 SentenceTransformer.preprocess。按截断后的 input_ids 宽度入队，计入特殊符号。取批后把张量右侧补齐，保留 modality，再执行模型原有的 Transformer、Pooling、Normalize 和 encode 对应的额外 L2 归一化。请求内的所有文本一次性校验容量，最多 32 条，超限整单拒绝。队列容量 64 指所有待处理文本，执行中的批次不计。配置过小时，大于该容量的合法 HTTP 批次也会收到 503。

各桶内部 FIFO。每次调度从上次出队桶的下一个位置开始，跳过空桶，最多取 4、2、1 条，直接执行，不等满。若一个请求跨多个批次，等待全部完成，按输入顺序返回。客户端断开时取消尚未出队的任务，已开始的模型计算不抢占。慢请求可能阻塞其他桶。

GET /batch-stats 返回进程启动以来累计的各桶请求数、推理批次数、预处理后的有效 Token、填充后位置、排队和模型毫秒，另含当前排队数、取消数、失败批次数和拒绝请求总数，不含用户文本。模型计时从提交给推理线程开始，包含补齐、计算、结果转换与线程调度。批次结果统计在 HTTP 交付之前。

## 隔离复跑

从 ai-chat 根目录运行，要求原串行服务在 127.0.0.1:8000，候选实例独占 127.0.0.1:18080。请使用空闲测试机，避免把过载用例发往业务端口。依赖原项目模型、Docker、Python 3.10+、Go 构建镜像和 Linux cgroup v2。

```bash
docker build --network host -t ai-chat/embedding-service:rr-stage embedding-service
docker run --rm --network none -v "$PWD/embedding-service/tests:/tests:ro" ai-chat/embedding-service:rr-stage python -m unittest discover -s /tests -p test_scheduler.py -v
docker run --name embedding-rr-check -d --network host -v "$PWD/models:/models:ro" ai-chat/embedding-service:rr-stage python -m uvicorn app:app --host 127.0.0.1 --port 18080
# 待候选服务 /health 就绪
python3 embedding-service/tests/test_embedding.py
python3 embedding-service/tests/test_overload.py
cd tools/embedding-rr
# 首次运行前确认 run 目录不存在，旧数据单独归档
bash run.sh >progress.log 2>&1
python3 report.py
docker stop embedding-rr-check
docker rm embedding-rr-check
```

## 指标

仅复算时在当前目录执行 python3 report.py。需要 run 下 36 份 JSON。每份含测试输入、每个协程各请求耗时、服务端编码及等待总时长、错误以及前后两次累计调度计数。脚本验证响应结果与各桶统计数量一致。

每轮切换并发顺序，固定 30 字和混合用例都用 1、2、4、8、16、32 个并发协程。每请求一条中文文本，闭环发压。每组预热 4 次，之后 15 秒停止新请求，计入尾部回包时间。固定长度文本按原单条压测语料轮换。混合用例每 30 条包含 21 条短文本、6 条中文本和 3 条长文本，以字符数 10/30/50、80/100/120、200/300/400 循环组合。最后不满 30 条的部分照实计入。结果只代表该模拟流量。

客户端采用 30 秒观察窗口以完整记录长尾，业务 cached-api 仍为 3 秒。within3s_qps 是 3 秒内成功返回数除以总时间，未模拟超时断开反馈。超 3 秒数量独立统计。HTTP 计时含 Go JSON 编解码和维度、归一化检查。P50/P95/P99 按最近秩。CPU 为容器 cgroup 时间除以墙钟时间，单核 100%，双核约 200%。内存为每 200 ms 采样的 memory.current，含计费的缓存。

rounds.csv 与 buckets.csv 分别为逐轮整体与分桶明细。summary.csv 和 bucket-summary.csv 中计数相加，其他列独立取三轮中位数，平均批量用文本数除以推理次数，填充率用 1 减有效 Token 总数与填充后总位置数之比。

完成主测试后、停止候选容器前可运行 bash timeout.sh 单独执行 3 秒超时复测。run/T16.json、run/T32.json 和 run/after*.json 仅用于该复测。python3 chart.py 读取 summary.csv 生成离线图表。
