import sys
exec(open('integration.py').read())
from playwright.sync_api import sync_playwright
errs=[]
with sync_playwright() as pw:
    b=pw.chromium.launch(); pg=b.new_page(viewport={"width":1400,"height":950})
    pg.on("pageerror", lambda e: errs.append(str(e)))
    pg.on("console", lambda m: errs.append(m.text) if m.type=="error" and "404" not in m.text else None)
    for t in ["game","inworld","elevenlabs"]:
        pg.goto("http://127.0.0.1:18080/#overview"); pg.evaluate(f"sessionStorage.setItem('vn-vt','{t}')")
        pg.goto("http://127.0.0.1:18080/#voices"); pg.wait_for_timeout(900)
        pg.screenshot(path=f"/tmp/s145-{t}.png", full_page=True)
    # harvest toggle round trip
    pg.locator("text=Harvest voice samples while I play").click(); pg.wait_for_timeout(800)
    st=api("/api/settings"); print("harvest after click:", st["harvest_samples"])
    pg.reload(); pg.wait_for_timeout(900)
    print("checkbox:", pg.locator("label:has-text('Harvest voice samples while I play') input").is_checked())
    pg.goto("http://127.0.0.1:18080/#settings"); pg.wait_for_timeout(700)
    b.close()
print("JS errors:", errs)
