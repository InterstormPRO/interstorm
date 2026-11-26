#!/usr/bin/env bash
set -u
cd /home/aleksey/paca/.tmp-lo-test || exit 1
echo "=== build ==="
time docker build -q -t paca-lo-test . || exit 1
echo "=== convert ==="
rm -rf out && mkdir -p out
time docker run --rm -v "$PWD/sample.docx:/work/input.docx:ro" -v "$PWD/out:/work/out" \
  -e HOME=/work/out paca-lo-test \
  sh -c 'soffice --headless --norestore --nolockcheck --nodefault --nofirststartwizard --invisible -env:UserInstallation=file:///work/out/profile --convert-to pdf --outdir /work/out /work/input.docx; echo "exit=$?"'
echo "=== results ==="
ls -la out
head -c 5 out/input.pdf; echo
grep -ac "DejaVu" out/input.pdf || true
echo "=== fonts available ==="
docker run --rm paca-lo-test sh -c 'fc-list 2>/dev/null | wc -l; fc-list 2>/dev/null | head -3'
