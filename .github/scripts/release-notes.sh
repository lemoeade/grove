#!/usr/bin/env bash
# 打印 GitHub Release 的说明：CHANGELOG.md 里这个版本那一节（## v1.2.3 — 日期 下面、到下一个 ## 为止，不含标题行），
# 后面接安装 / 更新的说明。release.yml 建草稿时用它当正文（gh 再在后面接上自动生成的对比链接）。
# 用法：release-notes.sh <版本，不带 v> [CHANGELOG.md]
set -euo pipefail

version="${1:?用法：release-notes.sh <版本> [CHANGELOG.md]}"
changelog="${2:-CHANGELOG.md}"

# unwrap 把 CHANGELOG 按 120 列折的行接回去：GitHub 的 Release 正文里换行就是换行，折行会把一句话断在半中间。
# 缩进开头、接着不是 "- " 的行接到上一行后面（空一格）；空行、代码块（```）里的原样。
unwrap() {
	awk '
		/^[[:space:]]*```/ { flush(); print; code = !code; next }
		code { print; next }
		/^[[:space:]]*$/ { flush(); print; next }
		/^[[:space:]]+[^[:space:]-]/ || /^[[:space:]]+-[^[:space:]]/ {
			if (buf != "") { sub(/^[[:space:]]+/, ""); buf = buf " " $0; next }
		}
		{ flush(); buf = $0 }
		function flush() { if (buf != "") print buf; buf = "" }
		END { flush() }
	'
}

section="$(awk -v v="$version" '
	BEGIN { want = "^## \\[?v?" v "\\]?([[:space:]]|$)"; gsub(/\./, "\\.", want) }
	/^## / { if (on) exit; if ($0 ~ want) { on = 1; next } }
	on { print }
' "$changelog" | sed -e '/./,$!d' | sed -e ':a' -e '/^\n*$/{$d;N;ba' -e '}' | unwrap)"

if [ -z "$section" ]; then
	echo "CHANGELOG 里没有 ## v$version 这一节，或者这一节是空的" >&2
	exit 1
fi

cat <<EOF
$section

## Install

**macOS** (Apple silicon, macOS 13 or later):

\`\`\`sh
curl -fsSL https://github.com/lemoeade/grove/releases/latest/download/install.sh | sh
\`\`\`

An installed Grove updates itself (Grove → Check for Updates…). The DMG below isn't notarized: after dragging Grove to Applications, allow it once in System Settings → Privacy & Security, or install with the command above instead.

**Linux** (preview, x86-64; needs GTK 3 and WebKitGTK): the same command installs Grove in \`~/.local\`, where it updates itself. The \`.deb\` and \`.rpm\` packages below install it in \`/opt/grove\` instead.

**Windows** (preview, x86-64): run \`grove-setup-$version-amd64.exe\` below, or in PowerShell:

\`\`\`powershell
irm https://github.com/lemoeade/grove/releases/latest/download/install.ps1 | iex
\`\`\`

The installer isn't signed yet, so SmartScreen warns the first time (More info → Run anyway).

The Linux and Windows builds are previews: Grove is made and tested on macOS, so expect rough edges there, and please report what breaks.
EOF
