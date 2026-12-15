#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")/run"
export CG=/sys/fs/cgroup$(cut -d: -f3 /proc/$(docker inspect -f '{{.State.Pid}}' ai-chat-local-embedding-service-1)/cgroup)
one(){
 test ! -e "$1.json"
 curl -fsS --max-time 10 http://127.0.0.1:8000/health >/dev/null
 date -Is
 ./bench "$@" || { test "$?" = 2 && test "$2" -ge 16 && sleep 20 || exit 1; }
}
for r in 1 2 3; do
 one E1_1_30_$r 1 30 1000 0
 for n in 10 30 50 100 200 400; do one E3_1_${n}_$r 1 $n 40 0; done
 for c in 1 2 4 8 16 32 64; do one E2_${c}_30_$r $c 30 0 60; done
 sleep 10
done
echo COMPLETE
