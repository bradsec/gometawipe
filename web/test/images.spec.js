import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import { readFile } from "node:fs/promises";
import { test, expect, photo, ai, file, upload, button, link, download, withChunk } from "./fixtures.js";

test.beforeEach(async ({ page }) => { await page.goto("./"); });

test("photo sample and pixel-preserving clean round trip", async ({ page }) => {
  await button(page, "Open photo").click();
  await expect(page.getByRole("heading", { name: "11 metadata items in 5 categories" })).toBeVisible();
  await expect(page.locator("#detail").getByText("35.66201° N, 121.25534° W")).toBeVisible();
  const fields = ["Apple", "iPhone 6 Plus", "June 2, 2016 at 9:23 AM"];
  for (const value of fields) await expect(page.locator("#detail").getByText(value, { exact: true }).filter({ visible: true }).first()).toBeVisible();

  const result = await download(page);
  expect(result.suggestedFilename()).toBe("photo_clean.jpg");
  const clean = await readFile(await result.path());
  expect(clean.equals(photo)).toBe(false);
  for (const value of [...fields, "Exif", "2024:05:18 16:30:00"]) expect(clean.includes(value)).toBe(false);

  const identical = await page.evaluate(async images => {
    const pixels = await Promise.all(images.map(async data => {
      const image = await createImageBitmap(new Blob([Uint8Array.from(atob(data), c => c.charCodeAt(0))], { type: "image/jpeg" }));
      const canvas = document.createElement("canvas");
      canvas.width = image.width;
      canvas.height = image.height;
      const ctx = canvas.getContext("2d", { willReadFrequently: true });
      // WebKit sometimes draws nothing at first, even for the untouched original.
      for (;;) {
        ctx.drawImage(image, 0, 0);
        const drawn = ctx.getImageData(0, 0, image.width, image.height);
        if (drawn.data.some(v => v)) return drawn;
        await new Promise(requestAnimationFrame);
      }
    }));
    const [a, b] = pixels;
    return a.width === b.width && a.height === b.height && a.data.every((v, i) => v === b.data[i]);
  }, [photo, clean].map(bytes => bytes.toString("base64")));
  expect(identical).toBe(true);
  await button(page, "Start over").click();
  await upload(page, file(result.suggestedFilename(), clean));
  await expect(page.getByRole("heading", { name: "No metadata found" })).toBeVisible();
});

test("each version shows its own SHA-256", async ({ page }) => {
  const sha256 = bytes => createHash("sha256").update(bytes).digest("hex");
  await upload(page, file("photo.jpg"));
  const hash = page.locator("#detail .reading").getByText(/^[0-9a-f]{64}$/);
  await expect(hash).toHaveText(sha256(photo));
  await page.locator("#detail .switch").getByText("Cleaned").click();
  const clean = await readFile(await (await download(page)).path());
  expect(clean.equals(photo)).toBe(false);
  await expect(hash).toHaveText(sha256(clean));
});

test("a kept HDR gain map comes with a privacy notice", async ({ page }) => {
  const gray = Buffer.from("/9j/2wCEAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDIBCQkJDAsMGA0NGDIhHCEyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMv/AAAsIAAEAAQEBEQD/xADSAAABBQEBAQEBAQAAAAAAAAAAAQIDBAUGBwgJCgsQAAIBAwMCBAMFBQQEAAABfQECAwAEEQUSITFBBhNRYQcicRQygZGhCCNCscEVUtHwJDNicoIJChYXGBkaJSYnKCkqNDU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6g4SFhoeIiYqSk5SVlpeYmZqio6Slpqeoqaqys7S1tre4ubrCw8TFxsfIycrS09TV1tfY2drh4uPk5ebn6Onq8fLz9PX29/j5+v/aAAgBAQAAPwD5/r//2Q==", "base64");
  const segment = (marker, data) => Buffer.concat([Buffer.from([0xff, marker, (data.length + 2) >> 8, (data.length + 2) & 255]), data]);
  const map = Buffer.concat([gray.subarray(0, 2), segment(0xe1, Buffer.from("urn:com:apple:photo:2020:aux:hdrgainmap HDRGainMap:HDRGainMapVersion='65536' HDRGainMap:HDRGainMapHeadroom='2'")), gray.subarray(2)]);
  const index = Buffer.alloc(62);
  index.write("MPF\0MM\0*\0\0\0\x08\0\x01", "latin1");
  index.set([0xb0, 2, 0, 7, 0, 0, 0, 32, 0, 0, 0, 26], 14);
  const size = gray.length + index.length + 4;
  index.writeUInt32BE(size, 34);
  index.writeUInt32BE(map.length, 50);
  index.writeUInt32BE(size - 10, 54);
  const notice = page.locator("#detail .notice", { hasText: "may still show what the edit hid" });

  await upload(page, file("plain.jpg"));
  await expect(link(page)).toBeVisible();
  await expect(notice).toHaveCount(0);
  await button(page, "Start over").click();
  await upload(page, file("iphone.jpg", Buffer.concat([gray.subarray(0, 2), segment(0xe2, index), gray.subarray(2), map])));
  await expect(notice).toBeVisible();
  await page.locator("#detail .switch").getByText("Cleaned").click();
  await expect(page.getByRole("heading", { name: "Metadata removed, HDR map kept" })).toBeVisible();
  await page.evaluate(() => { window.print = () => {}; });
  await button(page, /^Export PDF/).click();
  await expect(page.locator("#paper tr", { hasText: "HDR brightness" })).toContainText("Kept");
});

test("AI sample declaration and searchable credentials", async ({ page }) => {
  await button(page, "Open AI image").click();
  await expect(page.locator(".checks .found", { hasText: "AI and origin" })).toBeVisible();
  await expect(page.getByText("Made by generative AI")).toBeVisible();
  await expect(page.getByText(/Flowing ribbons of coral/)).toBeVisible();
  const search = page.getByRole("searchbox");
  await button(page, "Show JSON").click();
  await expect(search).toBeHidden();
  expect(JSON.parse(await page.locator("pre").innerText())[0].generator).toBe("Sample Image Generator");
  await button(page, "Show tree").click();
  const action = page.locator("details").getByText(/action: c2pa.created/);
  await search.fill("C2PA.CREATED");
  await expect(action).toBeVisible();
  await search.fill("no-match-here");
  await expect(action).toBeHidden();
  await search.clear();
  await expect(page.locator("summary").getByText("urn:sample")).toBeVisible();
});

test("removed details animate only once they are on screen", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 600 });
  await upload(page, file("photo.jpg"));
  await page.locator(".switch").getByText("Cleaned").click();
  const row = page.locator(".removed dd").last();
  const state = () => row.evaluate(n => getComputedStyle(n, "::after").animationPlayState);
  expect(await state()).toBe("paused");
  await row.scrollIntoViewIfNeeded();
  await expect.poll(state).toBe("running");
});

test("on a phone, switching versions animates the heading in view", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 664 });
  await upload(page, file("photo.jpg"));
  const heading = page.locator(".verdict h2");
  const bar = () => heading.evaluate(n => getComputedStyle(n, "::after").animationName);
  await expect(link(page)).toBeVisible();
  expect(await bar()).toBe("none");
  for (const view of ["Cleaned", "Original"]) {
    await page.locator(".switch").getByText(view).click();
    await expect(heading).toBeInViewport();
    expect(await bar()).toBe("wipe");
  }
  await page.emulateMedia({ reducedMotion: "reduce" });
  expect(await bar()).toBe("none");
});

test("images work where the browser has no crypto.subtle, as on plain HTTP", async ({ page }) => {
  await page.addInitScript(() => {
    const Original = Blob;
    window.Blob = class extends Original {
      constructor(parts, options) {
        const script = options?.type === "text/javascript";
        super(script ? ["Object.defineProperty(crypto, 'subtle', { value: undefined });", ...parts] : parts, options);
      }
    };
  });
  await page.reload();
  await upload(page, file("photo.jpg"));
  await expect(link(page)).toBeVisible();
  await expect(page.locator("#detail").getByText(createHash("sha256").update(photo).digest("hex"), { exact: true })).toBeVisible();
});

test("bad files do not interrupt the batch", async ({ page }) => {
  const errors = [
    [file("broken.jpg", photo.subarray(0, 12)), /incomplete or damaged/],
    [file("scan.tiff", Buffer.from("49492a0008000000", "hex"), "image/tiff"), /Export the image as JPEG or PNG/],
    [file("notes.txt", Buffer.from("notes"), "text/plain"), /not a supported image, video or audio file/],
  ];
  await upload(page, [file("photo.jpg"), ...errors.map(([input]) => input), file("ai.png", ai, "image/png")]);
  await expect(page.getByRole("heading", { level: 1 })).toContainText("3 could not be read");
  await expect(button(page, "Download 2 cleaned images")).toBeVisible();
  for (const [input, message] of errors) {
    await button(page, input.name).click();
    await expect(page.getByText(message)).toBeVisible();
    await expect(page.getByRole("link", { name: /Download cleaned/ })).toHaveCount(0);
  }
  await button(page, "ai.png").click();
  await expect(page.getByText("Made by generative AI")).toBeVisible();
});

test("ZIP preserves both distinct downloads with the same name", async ({ page }) => {
  await upload(page, [file("same.jpg"), file("same.jpg", ai, "image/png")]);
  const zip = await (await download(page, button(page, "Download 2 cleaned images"))).path();
  const files = JSON.parse(execFileSync("go", ["run", "unzip.go", zip], { cwd: import.meta.dirname, maxBuffer: 2 ** 26 }));
  expect(files.map(([name]) => name)).toEqual(["same_clean.jpg", "same_clean (2).jpg"]);
  const rows = button(page, /same\.jpg/);
  for (const [index, [, content]] of files.entries()) {
    await rows.nth(index).click();
    const bytes = await readFile(await (await download(page)).path());
    expect(Buffer.from(content, "base64").equals(bytes)).toBe(true);
  }
});

test("Google Maps opens only after a warning", async ({ page, context }) => {
  const visits = [];
  await context.route(/google\.com/, route => {
    visits.push(route.request().url());
    return route.fulfill({ contentType: "text/html", body: "map" });
  });
  await button(page, "Open photo").click();
  const show = button(page, "Show on Google Maps");
  await show.click();
  const warning = page.getByRole("dialog", { name: "You are leaving GoMetaWipe" });
  await expect(warning).toBeVisible();
  await button(page, "Cancel").click();
  await expect(warning).toBeHidden();
  await expect(show).toBeFocused();
  await expect(page.locator("#map-link")).not.toHaveAttribute("href");
  expect(visits).toEqual([]);

  await show.click();
  const open = page.getByRole("link", { name: "Open Google Maps" });
  await expect(open).toHaveAttribute("rel", "noopener noreferrer");
  const [tab] = await Promise.all([context.waitForEvent("page"), open.click()]);
  await tab.waitForURL(/^https:\/\/www\.google\.com\/maps\/search\/\?api=1&query=35\.66200\d*%2C-121\.2553\d*$/);
  expect(visits).toHaveLength(1);
  await expect(warning).toBeHidden();
});

test("an SVG's embedded images are cleaned too", async ({ page }) => {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"><image width="9" height="9" href="data:image/png;base64,${ai.toString("base64")}"/></svg>`;
  await upload(page, file("layers.svg", Buffer.from(svg), "image/svg+xml"));
  await expect(page.getByText("Made by generative AI", { exact: true })).toBeVisible();
  await page.locator(".switch").getByText("Cleaned").click();
  await expect(page.getByRole("heading", { name: "Metadata removed" })).toBeVisible();
  await expect(page.getByText("Images inside this SVG may still hold hidden data")).toHaveCount(0);
});

// credentials returns a C2PA chunk whose only action has these CBOR fields.
function credentials(...fields) {
  const text = (s) => Buffer.concat([s.length < 24 ? Buffer.from([0x60 + s.length]) : Buffer.from([0x78, s.length]), Buffer.from(s)]);
  const box = (kind, ...parts) => { const b = Buffer.concat([Buffer.alloc(4), Buffer.from(kind), ...parts]); b.writeUInt32BE(b.length); return b; };
  const parent = (id, label, ...parts) => box("jumb", box("jumd", Buffer.from(id), Buffer.from("00110010800000aa00389b7103", "hex"), Buffer.from(`${label}\0`)), ...parts);
  const actions = Buffer.concat([Buffer.from([0xa1]), text("actions"), Buffer.from([0x81, 0xa0 + fields.length]), ...fields.flat().map(text)]);
  return Buffer.concat([Buffer.from("caBX"), parent("c2pa", "c2pa", parent("c2ma", "urn:test", parent("c2as", "c2pa.assertions", parent("cbor", "c2pa.actions.v2", box("cbor", actions)))))]);
}

test("a watermark that the file declares is shown and never called removed", async ({ page }) => {
  await upload(page, file("made.png", withChunk(credentials(["action", "c2pa.edited"], ["description", "Applied imperceptible SynthID watermark."])), "image/png"));
  const row = page.locator("#detail dl > div", { hasText: "SynthID" });
  await expect(page.getByRole("heading", { name: "Watermarks", exact: true })).toBeVisible();
  await expect(row).toContainText("The file says it has one");
  await expect(page.locator(".checks .found", { hasText: "Watermark" })).toContainText("Declared in metadata");
  await expect(page.getByText("It is still in the cleaned copy.")).toBeVisible();
  await page.locator(".switch").getByText("Cleaned").click();
  await expect(row).toContainText("Not removed");
  await expect(page.getByText("It is still in the cleaned copy.")).toBeVisible();
  await page.evaluate(() => { window.print = () => {}; });
  await button(page, /^Export PDF/).click();
  await expect(page.locator("#paper tr", { hasText: "Declared in metadata" })).toContainText("SynthID (not removed)");
});

test("a denial is not reported as a watermark", async ({ page }) => {
  await upload(page, file("made.png", withChunk(credentials(["action", "c2pa.edited"], ["description", "No visible watermark was added."])), "image/png"));
  await expect(page.locator(".checks .found", { hasText: "Watermark" })).toContainText("Mentioned in metadata");
  await expect(page.getByText("This file says it has a watermark")).toHaveCount(0);
});

test("the word watermark in a prompt is only a mention", async ({ page }) => {
  await upload(page, file("made.png", withChunk("tEXtprompt\0a cat, no watermark"), "image/png"));
  const row = page.locator("#detail dl > div", { has: page.locator("dt", { hasText: /^Watermark$/ }) });
  await expect(row).toContainText("so it may have one");
  await expect(page.locator(".checks .found", { hasText: "Watermark" })).toContainText("Mentioned in metadata");
  await expect(page.getByText("This file says it has a watermark")).toHaveCount(0);
  await page.locator(".switch").getByText("Cleaned").click();
  await expect(row).toContainText("Mention removed");
});

test("an AI file without a mention gets no watermark notice", async ({ page }) => {
  await button(page, "Open AI image").click();
  await expect(page.getByText("Made by generative AI", { exact: true })).toBeVisible();
  await expect(page.locator("#detail")).not.toContainText(/watermarks?\b.*(remove|detect)/i);
});

// No browser in the tests can show HEIC, and this one holds no real picture.
test("HEIC photos are cleaned even when the browser cannot show them", async ({ page }) => {
  const photo = Buffer.from("AAAAGGZ0eXBoZWljAAAAAG1pZjFoZWljAAABBm1ldGEAAAAAAAAAJ2hkbHIAAAAAAAAAAHBpY3QAAAAAAAAAAAAAAABzZWNyZXQAAAAADnBpdG0AAAAAAAEAAAAsaWxvYwAAAABEAAACAAEAAAABAAABLAAAAAcAAgAAAAEAAAEzAAAAJAAAAE5paW5mAAAAAAACAAAAIGluZmUCAAAAAAEAAGh2YzFzZWNyZXQgbmFtZQAAAAAgaW5mZQIAAAAAAgAARXhpZnNlY3JldCBuYW1lAAAAAAxpcmVmAAAAAAAAACZpcHJwAAAACGlwY28AAAAWaXBtYQAAAAAAAAACAAEAAAIAAAAAGXhtbCAAAAAAPHg+c2VjcmV0PC94PgAAADltZGF0c2VjcmV0cGljdHVyZQAAAABNTQAqAAAACAABARAAAgAAAAYAAAAaAAAAAFBob25lAA==", "base64");
  await upload(page, file("IMG_1.HEIC", photo, ""));
  const detail = page.locator("#detail");
  await expect(detail).toContainText("This browser cannot show HEIC pictures.");
  await expect(detail.locator("dt", { hasText: "Camera model" })).toBeVisible();
  const cleaned = await readFile(await (await download(page, detail.getByRole("link", { name: "Download cleaned image" }))).path());
  expect(cleaned.length).toBe(photo.length);
  expect(cleaned.includes("Phone")).toBe(false);
  expect(cleaned.includes("picture")).toBe(true);
});
