import sys
exec(open('integration.py').read())
from playwright.sync_api import sync_playwright
errs=[]
with sync_playwright() as pw:
    b=pw.chromium.launch(); pg=b.new_page(viewport={"width":1400,"height":950})
    pg.on("console", lambda m: errs.append(m.text) if m.type=="error" and "404" not in m.text else None)
    pg.on("pageerror", lambda e: errs.append(str(e)))
    for name in ["overview","feed","conversations","calls","providers","keys","npcs","characters","voices","emotes","omnisight","player","actions","events","scripts","prompts","settings","log"]:
        send(snapshot(peds))
        pg.goto(f"http://127.0.0.1:18080/#{name}"); pg.wait_for_timeout(600)
        if name=="characters":
            pg.click("text=Open >> nth=0"); pg.wait_for_timeout(500)
        if name=="emotes":
            pg.fill("#eq","dance"); pg.click("text=Search"); pg.wait_for_timeout(400)
        pg.screenshot(path=f"/tmp/v11-{name}.png")
    b.close()
print("JS errors:", errs)
