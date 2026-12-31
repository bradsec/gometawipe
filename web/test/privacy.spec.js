import { test, expect, ai, file, upload, button, link, withChunk } from "./fixtures.js";

test("nothing is sent, and images work offline once the page has loaded", async ({ page, context, baseURL }) => {
  const requests = [];
  context.on("request", req => {
    if (!req.url().startsWith("blob:")) requests.push([req.method(), req.url()]);
  });
  const loaded = page.waitForEvent("requestfinished", req => req.url().endsWith("gometawipe.wasm"));
  await page.goto("./");
  await loaded;
  await page.waitForLoadState("networkidle");
  for (const [method, url] of requests) {
    expect(method).toBe("GET");
    expect(url.startsWith(baseURL)).toBe(true);
  }
  requests.length = 0;
  await upload(page, file("online.jpg"));
  await expect(link(page)).toBeVisible();
  await button(page, "Start over").click();
  await context.setOffline(true);
  await upload(page, file("local.jpg"));
  await expect(link(page)).toBeVisible();
  expect(page.workers()[0].url()).toMatch(/^blob:/);
  await expect(button(page, "Show on Google Maps")).toBeVisible();
  await button(page, "Start over").click();
  await upload(page, file("offline.png", ai, "image/png"));
  await expect(page.getByText("Made by generative AI")).toBeVisible();
  expect(requests).toEqual([]);
});

async function probe(url) {
  const directives = [];
  self.addEventListener("securitypolicyviolation", e => directives.push(e.effectiveDirective));
  const results = [];
  for (const method of ["GET", "POST"]) {
    try {
      await fetch(url, { method, mode: "no-cors", body: method === "POST" ? "probe" : undefined });
      results.push("allowed");
    } catch (error) {
      results.push(error.name);
    }
  }
  self.readDirectives = () => directives;
  return results;
}

test("page and blob worker block cross-origin reads and sends by CSP", async ({ page, context, baseURL }) => {
  const escaped = [];
  const other = baseURL.replace("127.0.0.1", "localhost") + "probe";
  await context.route(other, route => {
    escaped.push(route.request().method());
    return route.abort();
  });
  await page.goto("./");
  await upload(page, file("local.jpg"));
  await expect(link(page)).toBeVisible();
  for (const target of [page, page.workers()[0]]) {
    expect(await target.evaluate(probe, other)).toEqual(["TypeError", "TypeError"]);
    await expect.poll(() => target.evaluate(() => self.readDirectives())).toEqual(["connect-src", "connect-src"]);
  }
  expect(escaped).toEqual([]);
});

test("worker crash starts a fresh processor for the next file", async ({ page }) => {
  await page.goto("./");
  await upload(page, file("first.jpg"));
  await expect(link(page)).toBeVisible();
  const worker = page.workers()[0];
  const closed = new Promise(resolve => worker.once("close", resolve));
  await worker.evaluate(() => { setTimeout(() => { throw Error("test crash"); }, 0); });
  await closed;
  await upload(page, file("second.png", ai, "image/png"));
  await button(page, "Download 2 cleaned images").waitFor();
  await button(page, "second.png").click();
  await expect(page.getByText("Made by generative AI")).toBeVisible();
});

test("a crash fails only the active file and works offline", async ({ page, context }) => {
  const loaded = page.waitForEvent("requestfinished", req => req.url().endsWith("gometawipe.wasm"));
  await page.goto("./");
  await loaded;
  await page.waitForLoadState("networkidle");
  await context.setOffline(true);
  // Lose the worker in place of delivering the first image to it.
  await page.evaluate(() => {
    const post = Worker.prototype.postMessage;
    let crashed = false;
    Worker.prototype.postMessage = function (data, transfer) {
      if (crashed || !(data instanceof ArrayBuffer)) return post.call(this, data, transfer);
      crashed = true;
      this.onerror(new Event("error"));
    };
  });
  await upload(page, [file("first.jpg"), file("second.jpg")]);
  await expect(button(page, "first.jpg")).toContainText("Could not be read");
  await button(page, "second.jpg").click();
  await expect(link(page)).toBeVisible();
});

test("hostile name and PNG metadata stay literal", async ({ page }) => {
  await page.goto("./");
  const payload = '<img src=x onerror="window.injected=1"><script>window.injected=1</script>שלום\u202e' + "x".repeat(150);
  const name = payload.replace("</script>", "") + ".png";
  const png = withChunk("iTXtAuthor\0\0\0\0\0" + payload);
  await upload(page, file(name, png, "image/png"));
  await expect(page.getByRole("heading", { name, exact: true })).toBeVisible();
  await expect(page.getByText(payload.replace("\u202e", ""), { exact: true })).toBeVisible();
  await expect(page.locator("img[src=x]")).toHaveCount(0);
  await expect(page.locator('script:not([src])').filter({ hasText: "window.injected" })).toHaveCount(0);
  expect(await page.evaluate(() => window.injected)).toBeUndefined();
  await page.getByRole("img", { name: /Preview of/ }).evaluate(img => img.decode());
  await page.evaluate(() => document.fonts.ready.then(() => {}));
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
  expect(overflow).toBeLessThanOrEqual(0);
});

test("SVG preview is inert", async ({ page, context }) => {
  await page.goto("./");
  await page.waitForLoadState("networkidle");
  const requests = [];
  context.on("request", req => { if (!req.url().startsWith("blob:")) requests.push(req.url()); });
  await page.evaluate(() => addEventListener("message", e => { if (e.data === "ran") window.injected = true; }));
  const svg = '<svg xmlns="http://www.w3.org/2000/svg" width="30" height="30"><script>parent.postMessage("ran","*")</script><image href="http://127.0.0.1:45678/external.png" width="30" height="30"/></svg>';
  await upload(page, file("image.svg", Buffer.from(svg), "image/svg+xml"));
  const preview = page.getByRole("img", { name: "Preview of image.svg" });
  await expect(preview).toBeVisible();
  await preview.evaluate(img => img.decode());
  await page.locator("#detail").getByText("Cleaned", { exact: true }).click();
  await preview.evaluate(img => img.decode());
  expect(await page.evaluate(() => window.injected)).toBeUndefined();
  expect(requests).toEqual([]);
});
