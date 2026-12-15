#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")"
mkdir -p run
test ! -e run/stages.jsonl
docker run --rm --network none -v "$PWD:/bench" -w /bench quay.io/0voice/golang:1.20 sh -c 'gofmt -w bench.go && CGO_ENABLED=0 go build -o run/bench bench.go'
python3 profile.py run/app.py
python3 -m py_compile run/app.py
cat >run/override.yaml <<EOF
services:
  embedding-service:
    volumes:
      - $PWD/run/app.py:/app/app.py:ro
      - $PWD/run:/bench
EOF
docker logs ai-chat-local-embedding-service-1 >run/prior.log 2>&1
touch run/started
docker compose -f ../../ai-chat-stack/compose.yaml -f run/override.yaml up -d --no-deps --no-build --wait --wait-timeout 100 embedding-service
curl -fsS http://127.0.0.1:8000/health
echo
cd run
export CG=/sys/fs/cgroup$(cut -d: -f3 /proc/$(docker inspect -f '{{.State.Pid}}' ai-chat-local-embedding-service-1)/cgroup)
./bench CHECK 1 30 2 0 4
head -1 stages.jsonl
