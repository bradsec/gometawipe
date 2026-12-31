import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import { test, expect, file, upload, button, download } from "./fixtures.js";

function words(...values) {
  const bytes = Buffer.alloc(values.length * 4);
  values.forEach((v, i) => bytes.writeUInt32BE(v, i * 4));
  return bytes;
}

function box(type, ...parts) {
  const body = Buffer.concat(parts);
  return Buffer.concat([words(body.length + 8), Buffer.from(type, "latin1"), body]);
}

// Valid sample tables with deliberately undecodable media. The edit hides two seconds.
function movie(brand, ...extra) {
  const ft = box("ftyp", Buffer.from(brand), words(0));
  const data = box("mdat", Buffer.from("FRAMEprivate"));
  const stbl = box("stbl",
    box("stsd", words(0, 1), box("avc1", words(0, 1), Buffer.alloc(70), ...extra)),
    box("stts", words(0, 1, 1, 6000)), box("stsc", words(0, 1, 1, 1, 1)),
    box("stsz", words(0, 5, 1)), box("stco", words(0, 1, ft.length + 8)));
  const dinf = box("dinf", box("dref", words(0, 1), box("url ", words(1))));
  const mdia = box("mdia", box("mdhd", words(0, 0, 0, 1000, 6000, 0)),
    box("hdlr", words(0, 0), Buffer.from("vide"), words(0, 0, 0)), box("minf", dinf, stbl));
  const edit = box("edts", box("elst", words(0, 1, 2400, 2000, 65536)));
  const track = box("trak", box("tkhd", Buffer.alloc(84)), edit, mdia);
  const tag = (key, value) => box(key, words(value.length << 16), Buffer.from(value));
  const tags = box("udta", tag("©mak", "Private Camera"), tag("©xyz", "-27.500+153.000/"));
  const header = box("mvhd", words(0, 0, 0, 600, 2400), Buffer.alloc(80));
  return Buffer.concat([ft, data, box("moov", header, track, tags)]);
}

function checkClean(bytes, source) {
  expect(bytes.length).toBe(source.length);
  expect(bytes.indexOf("FRAME")).toBe(source.indexOf("FRAME"));
  for (const value of ["Private Camera", "-27.500", "private"]) expect(bytes.includes(value)).toBe(false);
}

test.beforeEach(async ({ page }) => { await page.goto("./"); });

test("video report, trim warning and download survive a failed preview", async ({ page }) => {
  const source = Buffer.concat([movie("qt  "), box("free", Buffer.alloc(2 ** 21, 1))]);
  await page.evaluate(() => {
    File.prototype.arrayBuffer = () => { throw Error("whole video read"); };
  });
  await upload(page, file("long".repeat(40) + ".MOV", source, "video/quicktime"));
  const detail = page.locator("#detail");
  await expect(detail.locator(".checks .found", { hasText: "Location" })).toBeVisible();
  for (const value of ["Private Camera", "27.50000° S, 153.00000° E", createHash("sha256").update(source).digest("hex")]) {
    await expect(detail.getByText(value, { exact: true })).toBeVisible();
  }
  const notice = detail.locator(".notice", { hasText: "trimmed parts" });
  await expect(notice).toBeVisible();
  const video = detail.locator("video");
  expect(await video.evaluate(v => v.controls && !v.muted && v.hasAttribute("playsinline") && !v.autoplay && v.preload === "metadata")).toBe(true);
  await video.dispatchEvent("error");
  await expect(detail.locator(".frame")).toContainText("You can still download it");
  const controls = detail.locator(page.viewportSize().width > 640 ? ".switch, .button, .actions button" : ".switch");
  const positions = () => controls.evaluateAll(nodes => nodes.map(n => Math.round(n.getBoundingClientRect().top + scrollY)));
  await page.evaluate(() => document.fonts.ready);
  const before = await positions();
  expect(before.length).toBeGreaterThan(page.viewportSize().width > 640 ? 3 : 0);
  await detail.locator(".switch").getByText("Cleaned").click();
  await expect(detail.getByRole("heading", { name: "Metadata removed" })).toBeVisible();
  await expect(notice).toBeVisible();
  await video.dispatchEvent("error");
  expect(await positions()).toEqual(before);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  const result = await download(page, detail.getByRole("link", { name: "Download cleaned video" }));
  checkClean(await readFile(await result.path()), source);
});

test("a video with sound but no picture says why", async ({ page }) => {
  await upload(page, file("clip.mov", movie("qt  "), "video/quicktime"));
  const frame = page.locator("#detail .frame");
  // Browsers without HEVC load the sound and report a picture with no width.
  // Dropping the source stops the sample from raising events of its own.
  const video = frame.locator("video");
  await video.evaluate(v => {
    v.removeAttribute("src");
    v.load();
    v.dispatchEvent(new Event("loadedmetadata"));
  });
  await expect(frame).toContainText("can play the sound but not the picture");
  await expect(video).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await video.evaluate(v => {
    Object.defineProperty(v, "videoWidth", { value: 1080 });
    v.dispatchEvent(new Event("resize"));
  });
  await expect(frame.locator("p")).toBeHidden();
});

test("a removed colour profile gives a warning", async ({ page }) => {
  await upload(page, file("clip.mov", movie("qt  ", box("colr", Buffer.from("profprivate ICC"))), "video/quicktime"));
  await expect(page.locator("#detail .notice", { hasText: "loses its colour profile" })).toBeVisible();
});

test("an unsupported video format is named as a video", async ({ page }) => {
  await upload(page, file("clip.avi", Buffer.from("not a supported video"), "video/x-msvideo"));
  await expect(page.locator("#detail")).toContainText("cannot read this video format");
});

test("video progress counts up to the finished report", async ({ page }) => {
  await page.evaluate(() => {
    window.seen = [];
    new MutationObserver(() => {
      const bar = document.querySelector("[role=progressbar]");
      const now = bar?.getAttribute("aria-valuenow");
      if (now != null && window.seen.at(-1) !== +now) window.seen.push(+now);
    }).observe(document.body, { subtree: true, childList: true, attributes: true });
  });
  await upload(page, file("clip.mov", Buffer.concat([movie("qt  "), box("free", Buffer.alloc(2 ** 23))]), "video/quicktime"));
  await expect(page.getByRole("link", { name: "Download cleaned video" })).toBeVisible();
  const seen = await page.evaluate(() => window.seen);
  expect(seen).toEqual(seen.toSorted((a, b) => a - b));
  expect(seen.length).toBeGreaterThan(5);
  expect(seen.at(-1)).toBe(100);
  await expect(page.getByRole("progressbar")).toHaveCount(0);
});

test("the progress strip fits, and stays still with reduced motion", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.evaluate(() => {
    const send = Worker.prototype.postMessage;
    Worker.prototype.postMessage = function (data, ...args) {
      if (!(data instanceof File)) send.call(this, data, ...args);
    };
  });
  await upload(page, file("clip.mov", movie("qt  "), "video/quicktime"));
  const bar = page.getByRole("progressbar", { name: "Checking this video" });
  await expect(bar).toBeVisible();
  await expect(bar).not.toHaveAttribute("aria-valuenow");
  expect(await bar.evaluate(n => getComputedStyle(n, "::after").animationName)).toBe("none");
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
});

test("mixed ZIP includes the cleaned video and image", async ({ page }) => {
  const source = movie("mp42");
  await upload(page, [file("clip.m4v", source, "video/mp4"), file("photo.jpg")]);
  const zip = await (await download(page, button(page, "Download 2 cleaned files"))).path();
  await expect(page.locator("#summary")).toContainText("of 2 files");
  const entries = JSON.parse(execFileSync("go", ["run", "unzip.go", zip], { cwd: import.meta.dirname }));
  expect(entries.map(([name]) => name)).toEqual(["clip_clean.m4v", "photo_clean.jpg"]);
  checkClean(Buffer.from(entries[0][1], "base64"), source);
});

test("dropping an oversized video refuses it before reading", async ({ page }) => {
  await page.evaluate(() => {
    const clip = new File([], "large.mp4", { type: "video/mp4" });
    Object.defineProperty(clip, "size", { value: 2 ** 31 + 1 });
    const event = new Event("drop", { bubbles: true, cancelable: true });
    Object.defineProperty(event, "dataTransfer", { value: { types: ["Files"], files: [clip] } });
    document.body.dispatchEvent(event);
  });
  await expect(page.locator("#detail")).toContainText("larger than 2 GB");
  await expect(page.getByRole("link", { name: /Download cleaned/ })).toHaveCount(0);
});

test("Cancel and Start over terminate pending video work", async ({ page }) => {
  await page.evaluate(() => {
    const send = Worker.prototype.postMessage;
    const stop = Worker.prototype.terminate;
    window.pending = 0;
    Worker.prototype.postMessage = function (data, ...args) {
      if (!(data instanceof File)) return send.call(this, data, ...args);
      window.pending++;
    };
    Worker.prototype.terminate = function () {
      window.pending--;
      stop.call(this);
    };
  });
  for (const action of ["Cancel", "Start over"]) {
    await upload(page, [file("movie.mp4", movie("mp42"), "video/mp4"), file("photo.jpg")]);
    await expect.poll(() => page.evaluate(() => window.pending)).toBe(1);
    await button(page, action).click();
    await expect.poll(() => page.evaluate(() => window.pending)).toBe(0);
    if (action === "Cancel") {
      await expect(page.getByRole("link", { name: "Download cleaned image" })).toBeVisible();
      await button(page, "Start over").click();
    }
    await expect(page.locator("#files")).toBeEmpty();
  }
});
