import sys
exec(open('integration.py').read())
from playwright.sync_api import sync_playwright
errs=[]
with sync_playwright() as pw:
    b=pw.chromium.launch(); pg=b.new_page(viewport={"width":1400,"height":950})
    pg.on("console", lambda m: errs.append(m.text) if m.type=="error" and "404" not in m.text else None)
    pg.on("pageerror", lambda e: errs.append(str(e)))
    send(snapshot(peds)); time.sleep(0.5)
    k = [n for n in api("/api/npcs")["known"] if n.get("bio")][0]
    pg.goto("http://127.0.0.1:18080/#npc/" + k["uuid"]); pg.wait_for_timeout(1200)
    pg.screenshot(path="/tmp/s1140-npc.png", full_page=True)
    pg.evaluate("sessionStorage.setItem('vn-bioedit','%s')" % k["uuid"]); pg.reload(); pg.wait_for_timeout(1000)
    pg.screenshot(path="/tmp/s1140-npc-edit.png", full_page=True)
    pg.goto("http://127.0.0.1:18080/#characters"); pg.wait_for_timeout(800)
    b.close()
print("JS errors:", errs)
