import sys
exec(open('integration.py').read())
from playwright.sync_api import sync_playwright
import json, urllib.request
errs=[]
with sync_playwright() as pw:
    b=pw.chromium.launch(); pg=b.new_page(viewport={"width":1400,"height":950})
    pg.on("console", lambda m: errs.append(m.text) if m.type=="error" and "404" not in m.text else None)
    pg.on("pageerror", lambda e: errs.append(str(e)))
    for name in ["overview","providers","keys","settings","events"]:
        pg.goto(f"http://127.0.0.1:18080/#{name}"); pg.wait_for_timeout(700)
    pg.goto("http://127.0.0.1:18080/#providers"); pg.wait_for_timeout(800)
    pg.select_option("#tts-e","inworld"); pg.wait_for_timeout(200)
    print("inworld model:", pg.input_value("#tts-m"), "key visible:", pg.is_visible("#tts-k"), "prov visible:", pg.is_visible("#tts-p"))
    pg.fill("#tts-m","inworld-tts-2-flash"); pg.fill("#tts-k","abc123base64")
    pg.locator(".ttsbox").scroll_into_view_if_needed(); pg.screenshot(path="/tmp/s132-tts.png")
    pg.click("text=💾 Save voice settings"); pg.wait_for_timeout(800)
    print("result:", pg.inner_text("#tts-res"))
    d=json.load(urllib.request.urlopen("http://127.0.0.1:18080/api/providers"))["tts"]; print(d)
    assert d["engine"]=="inworld" and d["provider"]=="inworld" and d["inworld_model"]=="inworld-tts-2-flash" and d["has_key"]["inworld"]
    pg.select_option("#tts-e","elevenlabs"); pg.wait_for_timeout(200)
    print("eleven model:", pg.input_value("#tts-m"))
    pg.select_option("#tts-e","windows"); pg.wait_for_timeout(200)
    print("windows: model visible", pg.is_visible("#tts-m"), "key visible", pg.is_visible("#tts-k"))
    pg.locator(".ttsbox").scroll_into_view_if_needed(); pg.screenshot(path="/tmp/s132-tts2.png")
    b.close()
print("JS errors:", errs)
