#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")"
mkdir run
docker run --rm --network none -v "$PWD:/bench" -w /bench quay.io/0voice/golang:1.20 sh -c 'gofmt -w bench.go && CGO_ENABLED=0 go build -o run/bench bench.go'
export CG=/sys/fs/cgroup$(cut -d: -f3 /proc/$(docker inspect -f '{{.State.Pid}}' embedding-rr-check)/cgroup)
cd run
for r in 1 2 3; do
 case $r in
  1) order="1 2 4 8 16 32";;
  2) order="32 16 8 4 2 1";;
  3) order="4 8 1 2 32 16";;
 esac
 for n in 30 0; do
  for c in $order; do
   date -Is
   ./bench "N${n}_C${c}_R${r}" "$c" "$n" 0 15
  done
 done
done
echo COMPLETE
