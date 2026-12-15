#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")"
grep -qx COMPLETE progress.log
test ! -f run/T32.json
docker run --rm --network none -v "$PWD:/bench" -w /bench quay.io/0voice/golang:1.20 sh -c 'CGO_ENABLED=0 go build -o run/deadline bench.go'
export CG=/sys/fs/cgroup$(cut -d: -f3 /proc/$(docker inspect -f '{{.State.Pid}}' embedding-rr-check)/cgroup)
cd run
for c in 16 32; do
    BUSINESS_TIMEOUT=1 ./deadline "T$c" "$c" 0 0 15 || test $? = 2
    sleep 2
    curl -fsS http://127.0.0.1:18080/batch-stats > "after$c.json"
done
python3 - <<'PY'
import json
from collections import Counter
for c in [16,32]:
    d=json.load(open(f"T{c}.json"))
    after=json.load(open(f"after{c}.json"))
    print("timeout",c, "failed",Counter(x['Error'] for group in d['rows'] for x in group if x['Error']))
    for k,v in after['buckets'].items():
        print(k,{f:v[f]-d['before']['buckets'][k][f] for f in ('cancelled','waiting','texts')})
        assert v['waiting']==0
PY
