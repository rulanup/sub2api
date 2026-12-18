#!/usr/bin/env bash
# 补推受 GitHub OAuth token workflow scope 限制的文件。
#
# 背景：gh 的 OAuth token 默认只有 gist/read:org/repo 三个 scope，缺少
# workflow scope 时，GitHub 会拒绝任何修改 .github/workflows/** 的推送，
# 且 Git Data API（POST /git/trees）同样返回 404，无法绕过。
#
# 用法：
#   1) gh auth refresh -h github.com -s workflow   # 需浏览器交互
#   2) bash tools/push-workflows.sh
#
# token 拿到 workflow scope 后，git push 本身就能成功，本脚本只是兜底路径。
set -euo pipefail

REPO="${REPO:-rulanup/sub2api}"
BRANCH="${BRANCH:-main}"
cd "$(git rev-parse --show-toplevel)"

if [[ -z "$(git diff --cached --name-only)" ]]; then
  echo "没有待推送的暂存改动"
  exit 0
fi

echo "待推送文件："
git diff --cached --name-only

if git push origin "$BRANCH" 2>/dev/null; then
  echo "git push 成功"
  exit 0
fi

echo "git push 被拒（大概率缺 workflow scope），改用 Git Data API"
python3 tools/push_workflows_api.py "$REPO" "$BRANCH"