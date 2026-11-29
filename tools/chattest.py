"""End-to-end chat test through the Caduceus link.

Plays the phone app: it talks plain HTTP and WebSocket to a local "caduceus client forward" port,
which carries everything through the relay to the agent and on to Hermes. No Hermes credential is used here.

Run with a Python that has `websockets` and `Pillow` (the Hermes venv has both):
    python chattest.py --base http://127.0.0.1:9120 --work DIR --out report.json

Steps: text turn, image to the model, file from the model, speech from the PC, speech to the PC, full voice turn.
"""
import argparse, base64, io, json, os, re, struct, sys, time, urllib.parse, urllib.request, uuid

from websockets.sync.client import connect


def log(*a):
    print(time.strftime("%H:%M:%S"), *a, flush=True)


class Chat:
    def __init__(self, base):
        self.base = base.rstrip("/")
        self.ws = connect(self.base.replace("http", "ws", 1) + "/api/ws", subprotocols=["hermes-gateway-v1"],
                          proxy=None, max_size=128 * 1024 * 1024, open_timeout=60)
        assert self.ws.subprotocol == "hermes-gateway-v1", self.ws.subprotocol
        first = json.loads(self.ws.recv(timeout=30))
        assert first["params"]["type"] == "gateway.ready", first
        self.n = 0
        self.session = None
        self.generation = None
        self.backlog = []

    def call(self, method, params, timeout=120):
        self.n += 1
        rid = self.n
        self.ws.send(json.dumps({"jsonrpc": "2.0", "id": rid, "method": method, "params": params}))
        end = time.time() + timeout
        while True:
            m = json.loads(self.ws.recv(timeout=max(1, end - time.time())))
            if m.get("id") == rid and "method" not in m:
                if "error" in m:
                    raise RuntimeError(f"{method}: {json.dumps(m['error'])[:400]}")
                return m.get("result")
            self.backlog.append(m)

    def events(self, timeout):
        end = time.time() + timeout
        while True:
            if self.backlog:
                m = self.backlog.pop(0)
            else:
                m = json.loads(self.ws.recv(timeout=max(1, end - time.time())))
            if m.get("method") == "event":
                yield m["params"]

    def create(self, cwd):
        r = self.call("session.create", {"request_id": str(uuid.uuid4()), "source": "gui", "cwd": cwd,
                                          "yolo": True, "title": "caduceus link test"})
        self.session = r["session_id"]
        self.generation = r.get("execution_generation")
        return r

    def turn(self, text, attachments=None, timeout=900):
        """Send one user message and collect the streamed reply. Returns a dict with text, timings, events."""
        params = {"session_id": self.session, "text": text, "submission_id": str(uuid.uuid4())}
        if attachments:
            params["attachments"] = attachments
        t0 = time.time()
        receipt = self.call("prompt.submit", params)
        adm = receipt["admission_id"]
        out = {"deltas": 0, "text": "", "first_token_s": None, "tools": [], "image_paths": [], "counts": {}, "approvals": 0}
        for ev in self.events(timeout):
            if ev.get("session_id") not in (None, self.session):
                continue
            typ, pl = ev.get("type"), ev.get("payload") or {}
            out["counts"][typ] = out["counts"].get(typ, 0) + 1
            if pl.get("execution_generation") is not None:
                self.generation = pl["execution_generation"]
            if typ == "message.delta" and pl.get("text"):
                if out["first_token_s"] is None:
                    out["first_token_s"] = round(time.time() - t0, 2)
                out["deltas"] += 1
            elif typ == "tool.start":
                out["tools"].append(pl.get("name"))
            elif typ == "tool.complete" and pl.get("image_path"):
                out["image_paths"].append(pl["image_path"])
            elif typ == "approval.request":
                out["approvals"] += 1
                self.call("approval.respond", {"session_id": self.session, "execution_generation": pl.get("execution_generation", self.generation),
                                               "prompt_id": pl["prompt_id"], "choice": "once"})
            elif typ == "clarify.request":
                self.call("clarify.respond", {"session_id": self.session, "execution_generation": pl.get("execution_generation", self.generation),
                                              "prompt_id": pl["prompt_id"], "answer": ""})
            elif typ == "error":
                out["error_event"] = pl.get("message")
            elif typ == "message.complete" and ev.get("admission_id") in (None, adm):
                out["text"] = pl.get("text") or ""
                out["status"] = pl.get("status")
                out["usage"] = pl.get("usage")
                if pl.get("error"):
                    out["error"] = str(pl.get("error"))[:300]
                break
        out["total_s"] = round(time.time() - t0, 1)
        return out

    def http(self, method, path, body=None, timeout=300):
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(self.base + path, data=data, method=method,
                                     headers={"content-type": "application/json"} if data else {})
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        t0 = time.time()
        with opener.open(req, timeout=timeout) as r:
            raw = r.read()
            return r.status, r.headers.get("content-type", ""), raw, round(time.time() - t0, 2)


def make_test_image(number):
    from PIL import Image, ImageDraw, ImageFont
    img = Image.new("RGB", (640, 360), (20, 60, 160))
    d = ImageDraw.Draw(img)
    d.ellipse((40, 60, 280, 300), fill=(220, 40, 40))
    try:
        font = ImageFont.truetype("arial.ttf", 110)
    except Exception:
        font = ImageFont.load_default()
    d.text((310, 120), str(number), fill=(255, 255, 255), font=font)
    buf = io.BytesIO()
    img.save(buf, "PNG")
    return buf.getvalue()


def png_size(b):
    if b[:8] != b"\x89PNG\r\n\x1a\n":
        return None
    return struct.unpack(">II", b[16:24])


def words(s):
    return re.findall(r"[a-z0-9]+", s.lower())


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://127.0.0.1:9120")
    ap.add_argument("--work", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--only", default="")
    a = ap.parse_args()
    os.makedirs(a.work, exist_ok=True)
    only = set(filter(None, re.split("[,+]", a.only)))
    want = lambda name: not only or name in only
    rep = {"base": a.base, "started": time.strftime("%Y-%m-%d %H:%M:%S"), "steps": {}}

    def save():
        json.dump(rep, open(a.out, "w", encoding="utf-8"), indent=1, ensure_ascii=False)

    def step(name, fn):
        if not want(name):
            return
        log("==", name)
        t0 = time.time()
        try:
            r = fn() or {}
            r.setdefault("ok", True)
        except Exception as e:  # keep going: each step is reported on its own
            r = {"ok": False, "exception": f"{type(e).__name__}: {e}"[:500]}
        r["step_s"] = round(time.time() - t0, 1)
        rep["steps"][name] = r
        log("  ", json.dumps({k: v for k, v in r.items() if k not in ("counts",)}, ensure_ascii=False)[:700])
        save()

    chat = Chat(a.base)
    info = chat.create(a.work)
    rep["session_id"] = chat.session
    rep["model"] = (info.get("info") or {}).get("model")
    log("session", chat.session, "model", rep["model"])

    # 1. Text both ways.
    def text_turn():
        token = "LINK-OK-%04d" % (int(time.time()) % 10000)
        r = chat.turn(f"Reply with exactly this and nothing else: {token}")
        r["expected"] = token
        r["ok"] = token in r["text"]
        return r
    step("text", text_turn)

    # 2. Image from the phone to the model.
    def image_up():
        number = 1000 + int(time.time()) % 9000
        png = make_test_image(number)
        att = chat.call("image.attach_bytes", {"session_id": chat.session, "content_base64": base64.b64encode(png).decode(),
                                               "filename": "phone-photo.png"})
        r = chat.turn("What number is written in this picture, and what colour is the circle? Answer in one short sentence.",
                      attachments=[{"path": att["path"], "mime": att["mime"]}])
        r.update(expected_number=number, image_bytes=len(png), ok=str(number) in r["text"] and "red" in r["text"].lower())
        return r
    step("image_to_model", image_up)

    # 3. A file made on the PC comes back to the phone.
    def image_down():
        r = chat.turn("Use Python with Pillow to create a 320x200 PNG named link-test.png in the current working folder: "
                      "a green background with a white filled circle in the middle. Then send me the picture.")
        paths = re.findall(r"MEDIA:\s*([^\s`\"'<>]+\.png)", r["text"]) + r["image_paths"]
        r["media_paths_in_reply"] = paths
        expected = os.path.join(a.work, "link-test.png")
        r["delivered_by_model"] = bool(paths)
        path = paths[0] if paths else expected
        status, ctype, raw, secs = chat.http("GET", "/api/fs/download?" + urllib.parse.urlencode({"path": path, "session_id": chat.session}))
        open(os.path.join(a.work, "downloaded-via-link.png"), "wb").write(raw)
        r.update(download_http=status, download_bytes=len(raw), download_s=secs, png_size=png_size(raw),
                 same_as_file_on_pc=os.path.exists(path) and open(path, "rb").read() == raw)
        r["ok"] = status == 200 and r["png_size"] == (320, 200) and r["same_as_file_on_pc"]
        return r
    step("file_from_model", image_down)

    sentence = "Please tell me the name of the largest planet in the solar system."

    # 4. Speech made on the PC arrives on the phone.
    def audio_down():
        status, _, raw, secs = chat.http("POST", "/api/audio/speak", {"text": sentence})
        j = json.loads(raw)
        audio = base64.b64decode(j["data_url"].split(",", 1)[1])
        open(os.path.join(a.work, "question." + j["mime_type"].split("/")[-1].replace("mpeg", "mp3")), "wb").write(audio)
        rep["_question_audio"] = j["data_url"]
        return {"http": status, "mime": j["mime_type"], "provider": j.get("provider"), "audio_bytes": len(audio), "seconds": secs,
                "ok": status == 200 and len(audio) > 2000}
    step("speech_from_pc", audio_down)

    # 5. A recording from the phone is transcribed on the PC.
    def audio_up():
        status, _, raw, secs = chat.http("POST", "/api/audio/transcribe", {"data_url": rep["_question_audio"]})
        j = json.loads(raw)
        got, wanted = words(j.get("transcript", "")), words(sentence)
        hit = sum(1 for w in wanted if w in got)
        rep["_transcript"] = j.get("transcript", "")
        return {"http": status, "provider": j.get("provider"), "transcript": j.get("transcript"), "seconds": secs,
                "words_matched": f"{hit} of {len(wanted)}", "ok": status == 200 and hit >= len(wanted) - 1}
    step("speech_to_pc", audio_up)

    # 6. Full voice turn: transcript in, answer out, answer spoken.
    def voice_turn():
        r = chat.turn(rep.get("_transcript") or sentence)
        status, _, raw, secs = chat.http("POST", "/api/audio/speak", {"text": r["text"][:600]})
        j = json.loads(raw)
        audio = base64.b64decode(j["data_url"].split(",", 1)[1])
        open(os.path.join(a.work, "answer.mp3"), "wb").write(audio)
        r.update(answer_audio_bytes=len(audio), speak_s=secs, ok="jupiter" in r["text"].lower() and len(audio) > 2000)
        return r
    step("voice_turn", voice_turn)

    rep.pop("_question_audio", None)
    rep.pop("_transcript", None)
    rep["finished"] = time.strftime("%Y-%m-%d %H:%M:%S")
    rep["all_ok"] = all(s.get("ok") for s in rep["steps"].values())
    save()
    log("ALL_OK" if rep["all_ok"] else "SOME_FAILED", {k: v.get("ok") for k, v in rep["steps"].items()})
    print("CHATTEST_DONE", flush=True)


if __name__ == "__main__":
    main()
