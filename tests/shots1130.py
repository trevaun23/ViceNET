import sys
exec(open('integration.py').read())
from playwright.sync_api import sync_playwright
errs=[]
with sync_playwright() as pw:
    b=pw.chromium.launch(); pg=b.new_page(viewport={"width":1400,"height":950})
    pg.on("console", lambda m: errs.append(m.text) if m.type=="error" and "404" not in m.text else None)
    pg.on("pageerror", lambda e: errs.append(str(e)))
    for name in ["plugins","settings","voices"]:
        send(snapshot(peds))
        pg.goto(f"http://127.0.0.1:18080/#{name}"); pg.wait_for_timeout(900)
        pg.screenshot(path=f"/tmp/s1130-{name}.png", full_page=(name=="settings"))
    pg.goto("http://127.0.0.1:18080/#plugins"); pg.wait_for_timeout(600)
    pg.click("text=Settings → >> nth=1"); pg.wait_for_timeout(800)
    pg.screenshot(path="/tmp/s1130-intel.png", full_page=True)
    api("/api/fw/plugins/sever", {"enabled": True}); time.sleep(1.5)
    pg.goto("http://127.0.0.1:18080/#plugins"); pg.wait_for_timeout(500)
    pg.evaluate("sessionStorage.setItem(\"vn-plugin\",\"sever\")"); pg.reload(); pg.wait_for_timeout(1500)
    pg.screenshot(path="/tmp/s1130-sever.png", full_page=True)
    print("actions:", [a["name"] for a in api("/api/fw/actions")["actions"] if a.get("source","").startswith("plugin")] if isinstance(api("/api/fw/actions"),dict) else "?")
    b.close()
print("JS errors:", errs)
