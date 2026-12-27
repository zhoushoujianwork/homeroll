#!/bin/sh
# Explicit opt-in setup. The inference executable never runs this script.
set -eu
umask 077
here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
root="$HOME/.homeroll/models/photo-index-v1"
mkdir -p "$root"
cd "$root"
if [ ! -x venv/bin/python ]; then
    uv venv --python 3.12 venv
fi
uv pip install --python venv/bin/python --only-binary :all: -r "$here/requirements.txt"

verify() {
    [ -f "$1" ] && [ "$(shasum -a 256 "$1" | cut -d' ' -f1)" = "$2" ]
}

fetch() {
    name=${1##*/}
    if verify "$name" "$2"; then return; fi
    printf 'Downloading %s\n' "$name"
    tmp=$(mktemp .download.XXXXXXXX)
    trap 'rm -f "$tmp"' EXIT
    curl --proto '=https' --proto-redir '=https' -fsSL --retry 3 --connect-timeout 20 \
        --max-time 1200 -o "$tmp" "https://huggingface.co/$1?download=true"
    if ! verify "$tmp" "$2"; then
        printf 'SHA-256 mismatch for %s\n' "$name" >&2
        exit 1
    fi
    mv -f "$tmp" "$name"
    trap - EXIT
}

siglip=onnx-community/siglip2-base-patch16-224-ONNX/resolve/dedd1e35000301332db9d8d769b3c0f9d5af72ad
fetch "$siglip/onnx/text_model_int8.onnx" 3a0603d3a00c05a80a6ded4743c16aaac7b1e62cdcc7e362e7ce418659b96400
fetch "$siglip/onnx/vision_model_int8.onnx" 0dd31785a2713f1113ef2272472165c69d580473dae38d7b47568ac587795e70
fetch "$siglip/tokenizer.model" 61a7b147390c64585d6c3543dd6fc636906c9af3865a5548f27f31aee1d4c8e2
fetch opencv/face_detection_yunet/resolve/3cc26e7f1014a5ee5d74a42acee58bafc9d0a310/face_detection_yunet_2023mar.onnx \
    8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4
fetch opencv/face_recognition_sface/resolve/3d7082438a6e4551e840c9b2bb60b71e8da4b524/face_recognition_sface_2021dec.onnx \
    0ba9fbfa01b5270c96627c4ef784da859931e02f04419c829e83484087c34e79
venv/bin/python -I -B "$here/test_helper.py"
