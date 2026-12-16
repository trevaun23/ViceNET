"""ViceNet's local Pocket-TTS voice server (2.1.14).

Kyutai's Pocket TTS (MIT, github.com/kyutai-labs/pocket-tts): a small text-to-speech model that runs on the CPU
(no GPU needed) and can clone a voice from a short recording. ViceNet.exe writes this file, starts it and stops it;
it only listens on 127.0.0.1.

  GET  /health   {"ready": bool, "error": str, "sample_rate": int, "threads": int, "cloning": bool}
  POST /speak    {"text", "voice"}  voice = one of Pocket TTS's own voices ("alba", "marius"...) or the path of a
                 WAV to clone -> audio/wav (16-bit mono). Each voice is prepared once and kept (a cloned one is
                 also saved as .safetensors next to its WAV, so it loads fast next time).
"""
import argparse
import io
import json
import os
import sys
import threading
import time
import traceback
import wave
from collections import OrderedDict
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

state = {"ready": False, "error": "", "sample_rate": 0, "threads": 0, "cloning": False}
model = None
gen_lock = threading.Lock()  # generate_audio isn't thread-safe: one line at a time
voices = OrderedDict()  # voice -> (signature, state)
MAX_VOICES = 64


def load(args):
    global model
    try:
        import torch
        from pocket_tts import TTSModel

        if args.threads > 0:
            torch.set_num_threads(args.threads)
        model = TTSModel.load_model()
        # the voice-cloning weights are gated on Hugging Face; without access Pocket TTS loads the weights without
        # cloning (its own voices still work)
        state.update(ready=True, sample_rate=int(model.sample_rate), threads=torch.get_num_threads(),
                     cloning=bool(getattr(model, "has_voice_cloning", True)))
        print("ready:", state, flush=True)
    except Exception as e:  # shown on the dashboard
        state["error"] = f"{type(e).__name__}: {e}"
        traceback.print_exc()


def voice_state(voice):
    if os.path.isfile(voice):
        sig = (os.path.getmtime(voice), os.path.getsize(voice))
    else:
        sig = None
    hit = voices.get(voice)
    if hit and hit[0] == sig:
        voices.move_to_end(voice)
        return hit[1]
    st = None
    if sig is not None:
        cached = os.path.splitext(voice)[0] + ".safetensors"
        if os.path.isfile(cached) and os.path.getmtime(cached) >= sig[0]:
            try:
                st = model.get_state_for_audio_prompt(cached)
            except Exception:
                st = None
        if st is None:
            st = model.get_state_for_audio_prompt(voice)
            try:
                from pocket_tts import export_model_state

                export_model_state(st, cached)
            except Exception:
                pass  # only a speed-up
    else:
        st = model.get_state_for_audio_prompt(voice)
    voices[voice] = (sig, st)
    while len(voices) > MAX_VOICES:
        voices.popitem(last=False)
    return st


def wav_bytes(audio, sr):
    import numpy as np

    a = audio.detach().cpu().numpy() if hasattr(audio, "detach") else np.asarray(audio)
    if a.ndim > 1:
        a = a[0]
    pcm = (np.clip(a.astype("float32"), -1.0, 1.0) * 32767.0).astype("<i2")
    buf = io.BytesIO()
    with wave.open(buf, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(sr)
        w.writeframes(pcm.tobytes())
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
        if not self.path.startswith("/speak"):
            return self.send(404, {"error": "not found"})
        if not state["ready"]:
            return self.send(503, {"error": state["error"] or "the model is still loading"})
        try:
            n = int(self.headers.get("Content-Length", "0"))
            req = json.loads(self.rfile.read(n) or b"{}")
            text = (req.get("text") or "").strip()
            voice = (req.get("voice") or "").strip()
            if not text or not voice:
                return self.send(400, {"error": "text and voice are needed"})
            t0 = time.time()
            with gen_lock:
                st = voice_state(voice)
                audio = model.generate_audio(st, text)
            body = wav_bytes(audio, state["sample_rate"])
            print(f"line: {len(text)} chars in {time.time() - t0:.2f}s", flush=True)
            self.send(200, body, "audio/wav")
        except Exception as e:
            traceback.print_exc()
            self.send(500, {"error": f"{type(e).__name__}: {e}"})


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=8891)
    ap.add_argument("--threads", type=int, default=2)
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
