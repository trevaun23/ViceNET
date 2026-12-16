"""ViceNet's local Qwen3-TTS voice server (2.0.71).

Clones each person's voice from their reference recording with Qwen3-TTS (Apache-2.0, github.com/QwenLM/Qwen3-TTS)
on your own GPU. ViceNet.exe writes this file, starts it and stops it; it only listens on 127.0.0.1.

  GET  /health   {"ready": bool, "error": str, "model": str, "device": str, "dtype": str}
  POST /clone    {"text", "ref_audio" (a WAV path), "ref_text" (its transcript, may be empty), "language", "key"}
                 -> audio/wav (16-bit mono). The clone prompt for each key (reference + transcript) is built once and
                 reused. No transcript: the speaker embedding only (x-vector mode; Qwen says quality may drop).
"""
import argparse
import io
import json
import os
import sys
import threading
import time
import traceback
from collections import OrderedDict
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

state = {"ready": False, "error": "", "model": "", "device": "", "dtype": ""}
model = None
gen_lock = threading.Lock()
prompts = OrderedDict()  # key -> (signature, clone prompt)
MAX_PROMPTS = 96


def load(args):
    global model
    try:
        import torch
        from qwen_tts import Qwen3TTSModel

        if args.device.startswith("cuda") and not torch.cuda.is_available():
            raise RuntimeError("PyTorch can't see a CUDA GPU (a CPU-only PyTorch, or no NVIDIA driver)")
        dtype = torch.float16
        if args.device.startswith("cuda") and torch.cuda.is_bf16_supported():
            dtype = torch.bfloat16
        kw = {"device_map": args.device, "dtype": dtype}
        try:
            import flash_attn  # noqa: F401  (optional: rarely available on Windows)
            kw["attn_implementation"] = "flash_attention_2"
        except Exception:
            pass
        model = Qwen3TTSModel.from_pretrained(args.model, **kw)
        state.update(model=args.model, device=args.device, dtype=str(dtype).replace("torch.", ""), ready=True)
        print("ready:", args.model, args.device, state["dtype"], flush=True)
    except Exception as e:  # shown on the dashboard
        state["error"] = f"{type(e).__name__}: {e}"
        traceback.print_exc()


def clone_prompt(key, ref_audio, ref_text):
    sig = (ref_audio, os.path.getmtime(ref_audio), ref_text)
    hit = prompts.get(key)
    if hit and hit[0] == sig:
        prompts.move_to_end(key)
        return hit[1]
    p = model.create_voice_clone_prompt(ref_audio=ref_audio, ref_text=ref_text or None,
                                        x_vector_only_mode=not ref_text)
    prompts[key] = (sig, p)
    while len(prompts) > MAX_PROMPTS:
        prompts.popitem(last=False)
    return p


def wav_bytes(samples, sr):
    import numpy as np
    import soundfile as sf

    buf = io.BytesIO()
    sf.write(buf, np.asarray(samples, dtype="float32"), sr, format="WAV", subtype="PCM_16")
    return buf.getvalue()


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *a):  # quiet: ViceNet logs the calls
        pass

    def send(self, code, body, ctype="application/json"):
        if isinstance(body, (dict, list)):
            body = json.dumps(body).encode()
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path.startswith("/health"):
            return self.send(200, state)
        self.send(404, {"error": "not found"})

    def do_POST(self):
        if not self.path.startswith("/clone"):
            return self.send(404, {"error": "not found"})
        if not state["ready"]:
            return self.send(503, {"error": state["error"] or "the model is still loading"})
        try:
            n = int(self.headers.get("Content-Length", "0"))
            req = json.loads(self.rfile.read(n) or b"{}")
            text = (req.get("text") or "").strip()
            ref = req.get("ref_audio") or ""
            if not text or not os.path.isfile(ref):
                return self.send(400, {"error": "text and an existing ref_audio file are needed"})
            lang = req.get("language") or "English"
            t0 = time.time()
            with gen_lock:  # one GPU: one line at a time
                p = clone_prompt(req.get("key") or ref, ref, (req.get("ref_text") or "").strip())
                wavs, sr = model.generate_voice_clone(text=text, language=lang, voice_clone_prompt=p)
            body = wav_bytes(wavs[0], sr)
            print(f"line: {len(text)} chars in {time.time() - t0:.2f}s", flush=True)
            self.send(200, body, "audio/wav")
        except Exception as e:
            traceback.print_exc()
            self.send(500, {"error": f"{type(e).__name__}: {e}"})


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=8890)
    ap.add_argument("--model", default="Qwen/Qwen3-TTS-12Hz-0.6B-Base")
    ap.add_argument("--device", default="cuda:0")
    args = ap.parse_args()
    threading.Thread(target=load, args=(args,), daemon=True).start()
    srv = ThreadingHTTPServer((args.host, args.port), Handler)
    print(f"listening on {args.host}:{args.port}", flush=True)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        pass
    sys.exit(0)


if __name__ == "__main__":
    main()
