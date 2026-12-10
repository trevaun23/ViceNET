import sys
exec(open('integration.py').read())
from playwright.sync_api import sync_playwright
errs=[]
with sync_playwright() as pw:
    b=pw.chromium.launch(); pg=b.new_page(viewport={"width":1400,"height":950})
    pg.on("pageerror", lambda e: errs.append(str(e)))
    pg.on("console", lambda m: errs.append(m.text) if m.type=="error" and "404" not in m.text else None)
    pg.goto("http://127.0.0.1:18080/#keys"); pg.wait_for_timeout(800)
    row=pg.locator("tr[data-id=openrouter]")
    row.locator(".k").fill("sk-or-v1-NEWKEY-123456"); row.locator(".k").blur(); pg.wait_for_timeout(600)
    row.locator("text=Test").click(); pg.wait_for_timeout(2500)
    print("test result:", row.locator(".res").inner_text())
    pg.reload(); pg.wait_for_timeout(800)
    print("after reload:", pg.locator("tr[data-id=openrouter] .k").input_value())
    for name in ["settings","providers","overview","voices"]:
        pg.goto(f"http://127.0.0.1:18080/#{name}"); pg.wait_for_timeout(700)
    b.close()
cfgnow=json.load(open(os.path.join(work,"config.json")))
print("saved key:", [p["api_key"] for p in cfgnow["providers"] if p["id"]=="openrouter"])
print("JS errors:", errs)
