#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")"
: "${id:?set id to the container name prefix}"
mkdir -p run
test ! -e run/torch_30_1.json
docker run --rm --network none -v "$PWD:/bench" -w /bench quay.io/0voice/golang:1.20 sh -c 'gofmt -w bench.go && CGO_ENABLED=0 go build -o run/bench bench.go'
cd run
unset BUSINESS_TIMEOUT
one(){
 local backend=$1 n=$2 c=$3
 export EMBED_URL=http://127.0.0.1:18080
 if [ "$backend" = torch ]; then export EMBED_URL=http://127.0.0.1:18081; fi
 curl -fsS "$EMBED_URL/health" | grep -q "\"backend\":\"$backend\""
 export CG=/sys/fs/cgroup$(cut -d: -f3 /proc/$(docker inspect -f '{{.State.Pid}}' "$id-$backend")/cgroup)
 date -Is
 if [ -z "${BUSINESS_TIMEOUT:-}" ]; then
    ./bench "${backend}_${n}_${c}" "$c" "$n" 0 15
 else
    ./bench "${backend}_deadline_${c}" "$c" 0 0 15 || test $? = 2
    sleep 2
    curl -fsS "$EMBED_URL/batch-stats" >"${backend}_drain_${c}.json"
 fi
}
order="torch onnx"
for n in 30 0; do
 for c in 1 2 4 8 16 32; do
    for backend in $order; do one "$backend" "$n" "$c"; done
    if [ "$order" = "torch onnx" ]; then order="onnx torch"; else order="torch onnx"; fi
 done
done
export BUSINESS_TIMEOUT=1
for c in 16 32; do
 for backend in $order; do one "$backend" 0 "$c"; done
 order="onnx torch"
done
echo COMPLETE
