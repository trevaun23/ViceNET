import sys
exec(open('integration.py').read())
from playwright.sync_api import sync_playwright
import json, urllib.request
errs=[]
with sync_playwright() as pw:
    b=pw.chromium.launch(); pg=b.new_page(viewport={"width":1400,"height":950})
    pg.on("console", lambda m: errs.append(m.text) if m.type=="error" and "404" not in m.text else None)
    pg.on("pageerror", lambda e: errs.append(str(e)))
    for name in ["emotes","settings","overview"]:
        send(snapshot(peds))
        pg.goto(f"http://127.0.0.1:18080/#{name}"); pg.wait_for_timeout(800)
        if name=="prompts":
            try:
                pg.click(".click >> nth=0"); pg.wait_for_timeout(600)
            except Exception as e: print("prompt open:", e)
        if name=="triggers":
            try:
                pg.click(".click >> nth=0"); pg.wait_for_timeout(600)
            except Exception as e: print("trigger open:", e)
        pg.screenshot(path=f"/tmp/s180-{name}.png", full_page=(name in ("knowledge","settings")))
    pg.goto("http://127.0.0.1:18080/#emotes"); pg.wait_for_timeout(900)
    api("/api/emotes/fixes", {"hash": "0x924F0761", "name": "Stand Hands On Hips (Female, Male)", "wrong": False})
    pg.reload(); pg.wait_for_timeout(900)
    print("fix rows:", pg.locator("#efix tr").count())
    assert pg.input_value("#ef-0x924F0761") == "Stand Hands On Hips (Female, Male)"
    hits = api("/api/emotes/search?q=phone")
    assert all(h["hash"] != "0x924F0761" for h in hits[:3]), hits[:3]
    pg.screenshot(path="/tmp/s180-emotes2.png", full_page=True)
    b.close()
print("JS errors:", errs)
