#!/usr/bin/env bash
# 本机跑整套测试，比 go test ./... 快：internal/ui、internal/app 的测试在一个进程里只能一个接一个跑
# （mygo 的信号图全进程一份），这里各编译一次，按名字切成几片，同时跑几个进程；别的包照常 go test。
# 用法：tools/test.sh [-race]    同时跑几个进程用 JOBS 改（默认 4，再多机器忙起来，等时间的测试反而容易超时）
set -euo pipefail
cd "$(dirname "$0")/.."

export GOTOOLCHAIN=auto
race=()
[ "${1:-}" = "-race" ] && race=(-race)
jobs="${JOBS:-4}"
out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT

for p in ui app; do
	go test -c ${race[@]+"${race[@]}"} -o "$out/$p.test" "./internal/$p"
	(cd "internal/$p" && "$out/$p.test" -test.list '^(Test|Fuzz|Example)') >"$out/$p.names"
	for i in 0 1 2 3 4 5; do # 片比进程多：慢的那片拖不住别的
		awk -v i=$i 'NR % 6 == i' "$out/$p.names" | paste -sd'|' - >"$out/$p.$i.run"
		echo "$p.$i" >>"$out/list"
	done
done

# 一片跑完才打印，几片的输出不混在一起；没过的打印全部，过了的只有一行。
shard() {
	local p="${1%%.*}" s=$SECONDS
	if (cd "internal/$p" && "$out/$p.test" -test.timeout 30m -test.run "^($(cat "$out/$1.run"))\$") >"$out/$1.log" 2>&1; then
		echo "ok    internal/$p（第 $((${1#*.} + 1)) 片）$((SECONDS - s))s"
	else
		cat "$out/$1.log"
		echo "FAIL  internal/$p（第 $((${1#*.} + 1)) 片）$((SECONDS - s))s"
		return 1
	fi
}
export -f shard
export out

fail=0
bash .github/scripts/test-shard.sh rest -count=1 -p 2 ${race[@]+"${race[@]}"} -timeout 30m >"$out/rest.log" 2>&1 &
rest=$!
xargs -n1 -P "$((jobs > 1 ? jobs - 1 : 1))" bash -c 'shard "$0"' <"$out/list" || fail=1
wait "$rest" || fail=1
grep -v 'no test files' "$out/rest.log" || true
echo "共 ${SECONDS}s"
exit "$fail"
