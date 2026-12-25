# The speech recognition service: Parakeet TDT 0.6B v3 (int8) behind a small HTTP API. Build from the repository root:
#   docker build -f stt/Dockerfile -t pigeondrop-stt stt
# The model is downloaded while the image is built and lies inside it (about 640 MB), so the container needs no
# network and starts without downloading anything. Run it with a memory limit of 3 GB and without swap
# (--memory=3g --memory-swap=3g): memory was measured up to a 60 second recording (docs/research/stt-comparison.md, section 7.4).

# The tag says which Python this is; the digest is what is pulled (Dependabot moves both).
FROM python:3.12-slim@sha256:d348349087e79cfc52b4a3eda389c62ff9cee8f71f01cafb9e0f4e3e7eb70c14
ENV PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1 PIP_NO_CACHE_DIR=1 HF_HOME=/models
# onnx-asr 0.12.0 is the version of the benchmark in docs/research/stt-benchmark, where the numbers in
# docs/research/stt-comparison.md come from;
# requirements.txt pins it together with everything it pulls in.
COPY requirements.txt /tmp/requirements.txt
RUN pip install -r /tmp/requirements.txt
# The model is fetched into HF_HOME once, at exactly the revision named below, and onnx-asr then loads it from the
# cache without the network. The revision is the last one before the model's author re-uploaded the files on
# 2026-12-12: from that upload on, the int8 model gave wrong text on x86-64 (the production VPS) while it still read
# correctly on arm64, and the service answered with empty or garbled text without an error. Before moving
# MODEL_REVISION, run the new revision on x86-64 (not only on a Mac) with real speech: stt/smoke.sh with the
# recordings of docs/research/stt-benchmark, and compare the texts. The cache then belongs to the unprivileged user
# below, which only reads it.
ARG MODEL_REVISION=96a516af41686ac16739edcdf3f3292d8cab5789
RUN python -c "from huggingface_hub import snapshot_download; snapshot_download('istupakov/parakeet-tdt-0.6b-v3-onnx', revision='$MODEL_REVISION', allow_patterns=['config.json', 'vocab.txt', 'nemo128.onnx', '*.int8.onnx'])" \
    && mkdir -p /models/hub/models--istupakov--parakeet-tdt-0.6b-v3-onnx/refs \
    && printf '%s' "$MODEL_REVISION" > /models/hub/models--istupakov--parakeet-tdt-0.6b-v3-onnx/refs/main \
    && HF_HUB_OFFLINE=1 python -c "import onnx_asr; onnx_asr.load_model('nemo-parakeet-tdt-0.6b-v3', quantization='int8')" \
    && chown -R 65532:65532 /models
ENV HF_HUB_OFFLINE=1

COPY app /app/app
WORKDIR /app
# A fixed non-root user, like the server's image.
USER 65532:65532
ENV PORT=8000
EXPOSE 8000
# 200 only once the model is loaded; loading takes a few seconds, a minute at most on a slow disk.
HEALTHCHECK --interval=30s --timeout=5s --start-period=90s --retries=3 \
    CMD ["python", "-c", "import os, sys, urllib.request; sys.exit(0 if urllib.request.urlopen('http://127.0.0.1:' + os.environ.get('PORT', '8000') + '/healthz', timeout=3).status == 200 else 1)"]
ENTRYPOINT ["python", "-m", "app.server"]
