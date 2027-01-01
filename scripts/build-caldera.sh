#!/usr/bin/env bash
# Builds the Caldera that this Saya uses, for the cards named below, the same
# way Saya does it on a user's computer. It needs about 20 GB of disk and half
# an hour on four cores, and no graphics card.
#   scripts/build-caldera.sh WORK_FOLDER "gfx1030 gfx1100"
# The result is in WORK_FOLDER/src; scripts/caldera-zip.sh packs it.
set -euo pipefail
[[ $# -eq 2 ]] || { echo 'usage: scripts/build-caldera.sh WORK_FOLDER "gfx1030 gfx1100"' >&2; exit 2; }
mkdir -p "$1"
work=$(realpath "$1") chips=$2
cd "$(dirname "$0")/.."
commit=$(python3 -c 'import json; print(json.load(open("internal/pin/engines.json"))["engines"]["caldera"]["version"])')
source=internal/basalt/basalt.go
rocm=$(sed -n 's/^\trocmVersion *= *"\(.*\)"$/\1/p' $source)
# One of AMD's archives has the compiler for every chip.
sha=$(sed -n 's/^\t"gfx110": .*SHA256: "\([0-9a-f]*\)".*/\1/p' $source)
[[ -n $rocm && ${#sha} -eq 64 ]]
cd "$work"
if [[ ! -d rocm ]]; then
	curl -fsSL --retry 5 -o rocm.tgz "https://stable.repo.amd.com/rocm/core/tarball/therock-dist-linux-gfx110X-all-$rocm.tar.gz"
	echo "$sha  rocm.tgz" | sha256sum -c
	mkdir rocm.part
	tar -xzf rocm.tgz -C rocm.part
	rm rocm.tgz
	mv rocm.part rocm
fi
rm -rf src
git init -q src
git -C src fetch -q --depth 1 https://github.com/yassinsolim/caldera "$commit"
git -C src checkout -q FETCH_HEAD
python3 -m venv tools
tools/bin/pip -q install cmake==4.5.1 ninja==1.13.2 uv
export ROCM_PATH=$work/rocm PATH=$work/tools/bin:$PATH CMAKE_BUILD_PARALLEL_LEVEL=$(nproc)
cd src
uv venv -q --python 3.13 .venv
uv pip install -q --python .venv/bin/python -r requirements.txt
./scripts/install.sh --arch "${chips// /;}" --models "qwen4exp;museglimmer" --skip-doctor
ls -l bin/
