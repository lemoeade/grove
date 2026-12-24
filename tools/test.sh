#!/usr/bin/env bash
# 跑测试，每个只跑一遍。internal/ui、internal/app 的测试在一个进程里只能一个接一个跑（mygo 的信号图全进程一份），
# 这里各编译一次，按名字切成几片，同时跑几个进程；别的包照常 go test。CI 和本机都用它。
# 用法：tools/test.sh [ui|app|rest|all] [-race]
#   ui = internal/ui，app = internal/app，rest = 其余所有包（新加的包自动落进来），all（默认）= 全部
#   JOBS：同时跑几个进程（默认 4，再多机器忙起来，等时间的测试反而容易超时）
set -euo pipefail
cd "$(dirname "$0")/.."

part=all
race=()
for a in "$@"; do
	case "$a" in
	ui | app | rest | all) part="$a" ;;
	-race) race=(-race) ;;
	*)
		echo "用法：tools/test.sh [ui|app|rest|all] [-race]，不认得 $a" >&2
		exit 2
		;;
	esac
done
export GOTOOLCHAIN=auto
jobs="${JOBS:-4}"
out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT

sharded=() # 要切开跑的包
case "$part" in
ui | app) sharded=("$part") ;;
all) sharded=(ui app) ;;
esac
: >"$out/list"
for p in ${sharded[@]+"${sharded[@]}"}; do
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
rest=
if [ "$part" = all ] || [ "$part" = rest ]; then
	mod="$(go list -m)"
	go list ./... | grep -vxF -e "$mod/internal/ui" -e "$mod/internal/app" >"$out/rest.pkgs"
	n=2 # 和切开的几片一起跑时让着它们
	[ "$part" = rest ] && n="$jobs"
	xargs go test -count=1 -p "$n" ${race[@]+"${race[@]}"} -timeout 30m <"$out/rest.pkgs" >"$out/rest.log" 2>&1 &
	rest=$!
	jobs=$((jobs > 1 ? jobs - 1 : 1))
fi
if [ -s "$out/list" ]; then
	xargs -n1 -P "$jobs" bash -c 'shard "$0"' <"$out/list" || fail=1
fi
if [ -n "$rest" ]; then
	wait "$rest" || fail=1
	grep -v 'no test files' "$out/rest.log" || true
fi
echo "共 ${SECONDS}s"
exit "$fail"
