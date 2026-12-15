# Embedding HTTP 压测

在 ai-chat 根目录的 tools/embedding-bench 中执行。用原 Compose 镜像临时挂载带计时的 app.py，不更改模型和服务源码。启动和恢复均会短暂中断 embedding-service。高并发会使真实请求超时，应在无业务窗口运行。先确认服务器配置与本次一致，包含 Linux cgroup v2、Docker Compose、Python 3、curl、本地 quay.io/0voice/golang:1.20、ai-chat-local-embedding-service-1、127.0.0.1:8000 及模型目录。需要服务器本地容器管理权限。

已有 run 目录时先单独存档，避免复用请求编号。构建和运行示例

```bash
cd tools/embedding-bench
set -e
test ! -e run
trap 'bash restore.sh' EXIT
bash setup.sh
bash run.sh > run/progress.log 2>&1
python3 report.py
```

若终端异常断开，先检查压测进程是否仍在运行，停止压测后执行 bash restore.sh 恢复。run/prior.log 是替换前的服务日志，留在服务器，不随压测原始数据分发。复算只需要解压数据包并在本目录运行 python3 report.py，无需启动服务。输出 rounds.csv、summary.csv 和 tables.md。

- bench.go 使用 Go 标准库，单次发送一条原文，3 秒超时，每组串行预热 12 次，不计入结果。连接池允许每主机 80 个空闲连接以支持长连接阶梯测试，区别于 cached-api 默认 HTTP Transport。闭环压测，每个并发工作协程收到结果或超时后发下一次，60 秒到期停止新请求，等待尾部请求并计入总耗时。失败占比超过 10% 时程序返回 2，run.sh 在高并发组后额外等待 20 秒清空排队任务。按每条响应的数量、维度和向量平方和误差不超过 0.001 验证结果。
- profile.py 仅对带测试编号的请求写入纳秒时间戳，不记录用户问题和向量。对原始服务做字符串定位插桩，依赖当前文件结构。app.py 的锁和 encode 调用不变。服务端日志 stages.jsonl 按请求 ID 对齐。时间戳差以毫秒汇总，原有 elapsed_ms 包含等锁时间。分词用 model.preprocess 计时，Transformer、CLS 池化与 Normalize 计各自 forward，encode 中额外归一化及框架开销归入其他编码。解析及调度包含 ASGI 入口至同步处理器进入的请求读取、解析、校验、线程池排队。序列化及框架包含响应对象就绪至发出响应头前的 FastAPI 处理。发送含 ASGI 发送及收尾。无单独的网络往返计时。统计包装和时间戳落盘有少量额外开销。
- E1 每轮 1000 条，E3 每档每轮 40 条，E2 每档每轮 60 秒。每轮顺序 E1、E3 升序、E2 升序。30 字基线为 12 条不同的编程、数学、日常中文片段循环，长度按 Unicode 码点计，含标点，长文本为拼接裁剪的合成数据。每份 JSON 的 inputs 保存准确输入，rows 按协程分组。30 字输入使用 32 Token，模型上限 512。所有流量来自本机。P95/P99 按最近秩统计，小样本 E3 的 P99 即最大值。
- rounds.csv 每行一组一轮，all_p95 含失败，其余客户端延迟仅成功样本。summary.csv 是三轮各指标中位数，计数相加，错误率按合计值计算。任一轮无成功请求时该组成功延迟中位数留空。服务端按实际完成编码的样本统计。CPU 统计容器 cgroup 使用时间除以墙钟时间，不包含同机压测进程。
