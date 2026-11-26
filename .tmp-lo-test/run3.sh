#!/usr/bin/env bash
cd /home/aleksey/paca/.tmp-lo-test || exit 1
echo "=== stray containers ==="
docker ps -a --format '{{.ID}} {{.Image}} {{.Status}}' | head
echo "=== convert with hard timeout ==="
docker run --rm -v "$PWD/sample.docx:/work/sample.docx:ro" paca-lo-test sh -c '
mkdir -p /tmp/conv/profile
cp /work/sample.docx /tmp/conv/input.docx
cd /tmp/conv
timeout -s KILL 60 soffice --headless --invisible --norestore --nolockcheck --nodefault --nofirststartwizard -env:UserInstallation=file:///tmp/conv/profile --convert-to pdf --outdir /tmp/conv /tmp/conv/input.docx
echo "exit=$?"
ls -la /tmp/conv
[ -f /tmp/conv/input.pdf ] && head -c 5 /tmp/conv/input.pdf && echo && du -h /tmp/conv/input.pdf
ps aux | head -20
' 2>&1 | tail -40
