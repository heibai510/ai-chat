#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")"
test ! -e run
base="$PWD"
trap 'if [ -f "$base/run/started" ]; then bash "$base/restore.sh"; fi' EXIT
bash setup.sh
export CG=/sys/fs/cgroup$(cut -d: -f3 /proc/$(docker inspect -f '{{.State.Pid}}' ai-chat-local-embedding-service-1)/cgroup)
cd run
grep -q '"batch": 4' stages.jsonl
for round in 1 2 3; do
 case "$round" in
  1) order="1 2 4 8 16 32";;
  2) order="32 16 8 4 2 1";;
  3) order="4 8 1 2 32 16";;
 esac
 for b in $order; do
   date -Is
   ./bench "B${b}_R${round}" 1 30 0 15 "$b"
 done
done
echo COMPLETE
cd ..

