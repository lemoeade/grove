#!/usr/bin/env bash
# 按分片跑 go test：ui = internal/ui，app = internal/app，rest = 其余所有包。
# 用法：test-shard.sh <ui|app|rest> [go test 的参数…]
# 三片合起来正好是 ./...，一个包不漏（新加的包自动落进 rest）。
set -euo pipefail

shard="${1:?用法：test-shard.sh <ui|app|rest> [参数…]}"
shift

mod="$(go list -m)"
case "$shard" in
ui) pkgs=("$mod/internal/ui") ;;
app) pkgs=("$mod/internal/app") ;;
rest)
	pkgs=()
	while IFS= read -r p; do
		case "$p" in
		"$mod/internal/ui" | "$mod/internal/app") ;;
		*) pkgs+=("$p") ;;
		esac
	done < <(go list ./...)
	;;
*)
	echo "不认得的分片：$shard（ui / app / rest）" >&2
	exit 2
	;;
esac

echo "go test $* ${pkgs[*]}"
exec go test "$@" "${pkgs[@]}"
