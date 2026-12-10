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
    pg.select_option("#tts-e","piper"); pg.wait_for_timeout(200)
    pg.wait_for_timeout(600)
    print("piper box:", pg.inner_text("#piper-box")[:200], "| model visible:", pg.is_visible("#tts-m"))
    pg.locator(".ttsbox").scroll_into_view_if_needed(); pg.screenshot(path="/tmp/s134-piper.png")
    pg.click("text=💾 Save voice settings"); pg.wait_for_timeout(800)
    print("result:", pg.inner_text("#tts-res"))
    b.close()
print("JS errors:", errs)
