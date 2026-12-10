import sys
exec(open('integration.py').read())
from playwright.sync_api import sync_playwright
import json, urllib.request
errs=[]
with sync_playwright() as pw:
    b=pw.chromium.launch(); pg=b.new_page(viewport={"width":1400,"height":950})
    pg.on("console", lambda m: errs.append(m.text) if m.type=="error" and "404" not in m.text else None)
    pg.on("pageerror", lambda e: errs.append(str(e)))
    for name in ["overview","memory","knowledge","prompts","triggers","settings","npcs","voices"]:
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
        pg.screenshot(path=f"/tmp/s150-{name}.png", full_page=(name in ("knowledge","settings")))
    pg.goto("http://127.0.0.1:18080/#knowledge"); pg.wait_for_timeout(800)
    n=pg.locator(".kn").count(); print("knowledge rows:", n); assert n>=50
    pg.fill("#kn-q","little cuba"); pg.wait_for_timeout(200); print("filtered:", pg.locator(".kn").count())
    pg.click("text=Which entries apply?"); pg.wait_for_timeout(600); print("why:", pg.inner_text("#kn-why"))
    pg.fill("#kn-q",""); pg.click("text=+ New entry"); pg.locator(".kn >> nth=0").locator("textarea").fill("Test fact."); pg.click("text=Save"); pg.wait_for_timeout(500)
    kn=json.load(urllib.request.urlopen("http://127.0.0.1:18080/api/fw/memory"))["knowledge"]
    assert any(k["content"]=="Test fact." for k in kn), "new entry not saved"
    pg.goto("http://127.0.0.1:18080/#settings"); pg.wait_for_timeout(700)
    pg.select_option('select[data-t="vanilla_mute"]', "talked"); pg.wait_for_timeout(800)
    st=json.load(urllib.request.urlopen("http://127.0.0.1:18080/api/settings"))
    print("vanilla_mute:", st.get("vanilla_mute"))
    b.close()
print("JS errors:", errs)
