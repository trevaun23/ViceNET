import sys
exec(open('integration.py').read())
from playwright.sync_api import sync_playwright
errs=[]
pages=["overview","feed","calls","conversations","bus","events","npcs","persistent","packages","characters","memory","omnisight","player","actions","triggers","prompts","assets","emotes","scripts","apidoc","providers","keys","voices","whisper","settings","log"]
with sync_playwright() as pw:
    b=pw.chromium.launch(); pg=b.new_page(viewport={"width":1400,"height":950})
    pg.on("console", lambda m: errs.append(m.text) if m.type=="error" and "404" not in m.text else None)
    pg.on("pageerror", lambda e: errs.append(str(e)))
    for name in pages:
        send(snapshot(peds))
        pg.goto(f"http://127.0.0.1:18080/#{name}"); pg.wait_for_timeout(700)
        body=pg.inner_text("main")
        if "Cannot read" in body or "null" in body.split("\n")[0]: errs.append(name+": "+body[:200])
        pg.screenshot(path=f"/tmp/s131-{name}.png", full_page=(name in ("overview","keys","providers")))
    # info tooltip + slider + back
    pg.goto("http://127.0.0.1:18080/#providers"); pg.wait_for_timeout(700)
    n=pg.locator(".mrow").count(); pg.click("text=+ Add model >> nth=0"); assert pg.locator(".mrow").count()==n+1
    pg.locator("tr[data-role] >> nth=0").locator(".mrow input.mn").last.fill("test/model-x")
    pg.locator(".mrow input.mt").first.fill("1.35")
    pg.hover("h1 .i"); pg.wait_for_timeout(200); assert pg.is_visible("#tip")
    pg.screenshot(path="/tmp/s131-tip.png")
    pg.click("text=Save roles >> nth=0"); pg.wait_for_timeout(500)
    import json, urllib.request
    roles=json.load(urllib.request.urlopen("http://127.0.0.1:18080/api/providers"))["roles"]
    print("default role models:", roles[0]["models"])
    assert any(m["name"]=="test/model-x" for m in roles[0]["models"]), "added model not saved"
    pg.goto("http://127.0.0.1:18080/#events"); pg.wait_for_timeout(500)
    pg.click("button.back"); pg.wait_for_timeout(500)
    print("after back:", pg.url)
    b.close()
print("JS errors:", errs)
