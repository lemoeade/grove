#!/usr/bin/env bash
# 等一个提交的 CI（ci.yml）有结果：通过了退出 0，没过退出 1。release.yml 用它，测试只在 CI 里跑一遍，发布时不再跑。
# 没分到机器的 CI 由 rerun.yml 自动重跑，所以刚看到没过时先等几分钟，看它有没有又跑起来。
# 用法：GH_TOKEN=… GITHUB_REPOSITORY=<owner/repo> wait-ci.sh <提交>
set -euo pipefail

sha="${1:?用法：wait-ci.sh <提交>}"
grace=300 # 没过、或者还没有这个提交的 CI，再等这么多秒才算数
quiet=0   # 已经这样多久了
last=

# 只看跑过全部测试的：每晚那次（schedule）只跑 -race，PR 的跑的是合并后的另一个提交
runs="repos/$GITHUB_REPOSITORY/actions/workflows/ci.yml/runs?head_sha=$sha&per_page=50"
pick='[.workflow_runs[] | select(.event == "push" or .event == "workflow_dispatch")]
	| if any(.[]; .conclusion == "success") then "passed " + ([.[] | select(.conclusion == "success")][0].html_url)
	  elif any(.[]; .status != "completed") then "running " + ([.[] | select(.status != "completed")][0].html_url)
	  elif length > 0 then "failed " + .[0].html_url
	  else "none -" end'

while :; do
	read -r state url < <(gh api "$runs" --jq "$pick" || echo "error -")
	if [ "$state" != "$last" ]; then
		echo "$(date -u +%T) $state $url"
		last="$state" quiet=0
	fi
	case "$state" in
	passed) exit 0 ;;
	failed | none)
		if [ "$quiet" -ge "$grace" ]; then
			if [ "$state" = none ]; then
				echo "::error::$sha 没有跑过 CI：先把它推上 main"
			else
				echo "::error::$sha 的 CI 没过：$url"
			fi
			exit 1
		fi
		;;
	esac
	sleep 20
	quiet=$((quiet + 20))
done
