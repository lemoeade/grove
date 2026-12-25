#!/usr/bin/env bash
# mygo build 之后，把这次要发的文件收进一个目录：SHA256SUMS、它列出来的每一个，和更新清单。
# 用法：release-files.sh <目录>
set -euo pipefail

to="${1:?用法：release-files.sh <目录>}"
mkdir -p "$to"
cp build/SHA256SUMS build/*/update-*.json "$to/"
while read -r _ name; do
	cp build/*/"$name" "$to/"
done <build/SHA256SUMS
ls -l "$to"
