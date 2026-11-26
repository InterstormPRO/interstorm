#!/usr/bin/env bash
set -u
cd /home/aleksey/paca/.tmp-lo-test || exit 1
docker run --rm -v "$PWD/sample.docx:/work/sample.docx:ro" paca-lo-test sh -c '
set -e
mkdir -p /tmp/conv/profile
cp /work/sample.docx /tmp/conv/input.docx
cd /tmp/conv
HOME=/tmp/conv soffice --headless --invisible --norestore --nolockcheck --nodefault --nofirststartwizard -env:UserInstallation=file:///tmp/conv/profile --convert-to pdf --outdir /tmp/conv /tmp/conv/input.docx
echo "--- files ---"
ls -la /tmp/conv
echo "--- magic ---"
head -c 5 /tmp/conv/input.pdf; echo
echo "--- dejavu refs ---"
grep -ac DejaVu /tmp/conv/input.pdf || true
echo "--- second run (warm profile) ---"
time HOME=/tmp/conv soffice --headless --invisible --norestore --nolockcheck --nodefault --nofirststartwizard -env:UserInstallation=file:///tmp/conv/profile --convert-to pdf --outdir /tmp/conv /tmp/conv/input.docx >/dev/null
'
