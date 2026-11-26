#!/usr/bin/env bash
# Temporary helper: report CRLF line endings among changed files, and convert
# them to LF in place when given --fix. The Windows-side editors/tools that
# write into this WSL checkout can emit CRLF; the Go tree here is LF-only.
set -uo pipefail
cd /home/aleksey/paca || exit 1

fix=0
if [ "${1:-}" = "--fix" ]; then
  fix=1
fi

git status --porcelain | awk '{print $2}' | while read -r f; do
  case "$f" in
    */) continue ;;
  esac
  if [ ! -f "$f" ]; then
    continue
  fi
  if grep -qU $'\r' "$f"; then
    if [ "$fix" = "1" ]; then
      sed -i 's/\r$//' "$f"
      echo "fixed $f"
    else
      echo "CRLF $f"
    fi
  fi
done
