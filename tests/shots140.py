import sys
exec(open('integration.py').read())
from playwright.sync_api import sync_playwright
errs=[]
with sync_playwright() as pw:
    b=pw.chromium.launch(); pg=b.new_page(viewport={"width":1400,"height":950})
    pg.on("console", lambda m: errs.append(m.text) if m.type=="error" and "404" not in m.text else None)
    pg.on("pageerror", lambda e: errs.append(str(e)))
    for name in ["phone","settings","overview","providers"]:
        pg.goto(f"http://127.0.0.1:18080/#{name}"); pg.wait_for_timeout(900)
        if name=="phone": pg.screenshot(path="/tmp/s140-phone.png")
    b.close()
print("JS errors:", errs)
