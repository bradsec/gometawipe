import { test, expect, ai, photo, file, upload, button, link, download, withChunk } from "./fixtures.js";

const title = page => page.getByRole("heading", { level: 1 });

async function layout(page) {
  await expect(title(page)).toHaveCount(1);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
}

async function tabTo(page, target) {
  for (let i = 0; i < 12; i++) {
    await page.keyboard.press("Tab");
    if (await target.evaluate(node => node === document.activeElement)) return;
  }
  await expect(target).toBeFocused();
}

test.beforeEach(async ({ page }) => { await page.goto("./"); });

test("keyboard sample, version arrows and download", async ({ page }) => {
  await layout(page);
  await tabTo(page, button(page, "Open photo"));
  await page.keyboard.press("Enter");
  await expect(link(page)).toBeVisible();
  await expect(title(page)).toBeFocused();
  await layout(page);
  await tabTo(page, page.getByRole("radio", { name: "Original" }));
  await page.keyboard.press("ArrowRight");
  await expect(page.getByRole("radio", { name: "Cleaned" })).toBeChecked();
  await expect(page.getByText("Metadata removed")).toBeVisible();
  await page.keyboard.press("ArrowLeft");
  await expect(page.getByText("11 metadata items in 5 categories")).toBeVisible();
  await tabTo(page, link(page));
  const [result] = await Promise.all([page.waitForEvent("download"), page.keyboard.press("Enter")]);
  expect(result.suggestedFilename()).toBe("photo_clean.jpg");
  expect(await result.failure()).toBeNull();
});

test("add, select, remove and reset retain keyboard focus", async ({ page }) => {
  await upload(page, file("first.jpg"));
  await expect(link(page)).toBeVisible();
  const add = button(page, "Add files");
  // Listen before moving focus. Playwright can miss a picker that opens while it starts to listen.
  const opened = page.waitForEvent("filechooser");
  await add.focus();
  await page.keyboard.press("Enter");
  const chooser = await opened;
  await chooser.setFiles(file("second.jpg"));
  await expect(button(page, "Download 2 cleaned images")).toBeVisible();
  await expect(add).toBeFocused();
  await layout(page);
  const second = button(page, "second.jpg");
  await second.focus();
  await page.keyboard.press("Enter");
  await expect(second).toBeFocused();
  await button(page, "Remove from list").click();
  await expect(title(page)).toBeFocused();
  await expect(second).toHaveCount(0);
  await expect(page.getByRole("heading", { name: "first.jpg" })).toBeVisible();
  await button(page, "Start over").click();
  await expect(button(page, /Choose files/)).toBeFocused();
  await expect(link(page)).toHaveCount(0);
  await layout(page);
});

test("theme survives reload", async ({ page }) => {
  await button(page, "Dark theme").click();
  await page.reload();
  await expect(button(page, "Light theme")).toBeVisible();
  await expect(page.locator("html")).toHaveCSS("color-scheme", "dark");
});

for (const type of ["paste", "drop"]) {
  test(type + " accepts an image", async ({ page }) => {
    await page.evaluate(({ data, type }) => {
      const transfer = new DataTransfer();
      transfer.items.add(new File([Uint8Array.from(atob(data), c => c.charCodeAt(0))], type + ".jpg", { type: "image/jpeg" }));
      const event = new Event(type, { bubbles: true, cancelable: true });
      Object.defineProperty(event, type === "paste" ? "clipboardData" : "dataTransfer", { value: transfer });
      document.body.dispatchEvent(event);
    }, { data: photo.toString("base64"), type });
    await expect(page.getByRole("heading", { name: type + ".jpg" })).toBeVisible();
    await expect(page.locator("#detail").getByText("35.66201° N, 121.25534° W")).toBeVisible();
  });
}

test("40 MiB JPEG allows interaction during processing", async ({ page }) => {
  await page.evaluate(data => {
    const bytes = Uint8Array.from(atob(data), c => c.charCodeAt(0));
    // Each JPEG comment including its marker is 64 KiB.
    const comment = new Uint8Array(65536);
    comment.set([255, 254, 255, 254]);
    const parts = [bytes.slice(0, 2), ...Array(640).fill(comment), bytes.slice(2)];
    const transfer = new DataTransfer();
    transfer.items.add(new File(parts, "large.jpg", { type: "image/jpeg" }));
    const picker = document.querySelector("input[type=file]");
    picker.files = transfer.files;
    picker.dispatchEvent(new Event("change"));
    requestAnimationFrame(() => {
      if (document.querySelector("#summary").textContent.startsWith("Checking")) {
        document.querySelector("#theme").click();
      }
    });
  }, photo.toString("base64"));
  await expect(button(page, "Light theme")).toBeVisible();
  await expect(page.locator("#detail").getByText("35.66201° N, 121.25534° W")).toBeVisible({ timeout: 20000 });
  await expect(link(page)).toBeVisible();
});

test("focus survives completion of a queued image", async ({ page }) => {
  await upload(page, file("first.jpg"));
  await expect(link(page)).toBeVisible();
  // Focus the list synchronously before the worker can finish the second file.
  await page.evaluate(() => {
    window.addEventListener("change", () => {
      const row = document.querySelector('button[aria-current="true"]');
      row.focus();
      window.focusedBeforeCompletion = document.activeElement === row;
    }, { once: true });
  });
  await upload(page, file("second.jpg"));
  await expect(button(page, "Download 2 cleaned images")).toBeVisible();
  expect(await page.evaluate(() => window.focusedBeforeCompletion)).toBe(true);
  const focused = await page.evaluate(() => document.activeElement.tagName);
  expect(focused).not.toBe("BODY");
});

test("start over leaves nothing behind and drops waiting files", async ({ page }) => {
  // Hold the first read, so that both files are unfinished when the list is cleared.
  await page.evaluate(() => {
    window.reads = [];
    const read = File.prototype.arrayBuffer;
    File.prototype.arrayBuffer = async function () {
      window.reads.push(this.name);
      if (this.name === "first.jpg") await new Promise(resolve => { window.release = resolve; });
      return read.call(this);
    };
  });
  await upload(page, [file("first.jpg"), file("second.jpg")]);
  await expect.poll(() => page.evaluate(() => window.reads)).toEqual(["first.jpg"]);
  await button(page, "Start over").click();
  await page.evaluate(() => window.release());
  await expect(page.locator("#files")).toBeEmpty();
  await expect(page.locator("#detail")).toBeEmpty();
  await expect(page.locator("#status")).toBeEmpty();
  await upload(page, file("third.jpg"));
  await expect(link(page)).toBeVisible();
  await expect(page.locator("#files li")).toHaveCount(1);
  expect(await page.evaluate(() => window.reads)).toEqual(["first.jpg", "third.jpg"]);
});

test("metadata names and comments cannot pose as findings", async ({ page }) => {
  const names = ["Coordinates", "constructor", "toString"];
  await upload(page, names.map(name => file(name + ".png", withChunk(`tEXt${name}\0value of ${name}`), "image/png")));
  for (const name of names) {
    await button(page, name + ".png").click();
    await expect(page.getByText("value of " + name)).toBeVisible();
  }
  const svg = '<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"><title>not trainedAlgorithmicMedia</title></svg>';
  await upload(page, file("drawing.svg", Buffer.from(svg), "image/svg+xml"));
  await button(page, "drawing.svg").click();
  await expect(page.getByRole("heading", { name: "drawing.svg" })).toBeVisible();
  await expect(page.getByText("Made by generative AI")).toHaveCount(0);
});

test("an image that cannot be inspected has no report to save", async ({ page }) => {
  const chunk = Buffer.alloc((17 << 20) + 4, "x");
  chunk.write("tEXt");
  await upload(page, file("huge.png", withChunk(chunk), "image/png"));
  await expect(link(page)).toBeVisible();
  await expect(button(page, /report/)).toHaveCount(0);
});

test("the drop area's icon stops by itself and respects reduced motion", async ({ page }) => {
  const blade = page.locator(".wiper .blade");
  const style = () => blade.evaluate((n) => { const s = getComputedStyle(n); return [s.animationName, s.animationIterationCount]; });
  expect(await style()).toEqual(["wiper-blade", "2"]);
  await page.emulateMedia({ reducedMotion: "reduce" });
  expect((await style())[0]).toBe("none");
});

test("the footer shows the version and links to its notes", async ({ page }) => {
  const version = page.locator("footer").getByRole("link", { name: /^Version / });
  await version.scrollIntoViewIfNeeded();
  const tops = await page.locator("body > footer a").evaluateAll((all) => all.map((a) => Math.round(a.getBoundingClientRect().top)));
  expect(new Set(tops).size).toBe(1);
  await expect(version).toBeInViewport();
  await expect(version).toHaveText(/^(v\d+\.\d+\.\d+(-dev)?|dev)$/);
  await expect(version).toHaveAttribute("href", /^https:\/\/github\.com\/bradsec\/gometawipe\/(releases\/tag\/v[\w.+-]+|blob\/main\/CHANGELOG\.md)$/);
});

test("toasts confirm actions and report a blocked copy", async ({ page }) => {
  const toast = page.locator("#toast");
  await page.evaluate(() => {
    let blocked = false;
    Object.defineProperty(navigator, "clipboard", { value: {
      writeText: async () => { if (blocked) throw Error("denied"); blocked = true; },
    } });
  });
  await upload(page, [file("one.jpg"), file("two.jpg")]);
  const copy = button(page, "Copy Coordinates");
  await copy.click();
  await expect(toast).toHaveText("Coordinates copied");
  await expect(toast).toBeVisible();
  await copy.click();
  await expect(toast).toContainText("Copying was blocked");
  await page.keyboard.press("Tab");
  await expect(toast).toBeEmpty();
  await Promise.all([page.waitForEvent("download"), button(page, "Download 2 cleaned images").click()]);
  await expect(toast).toHaveText("Downloading 2 cleaned images as a zip file");
  await layout(page);
  await button(page, "Remove from list").click();
  await expect(toast).toHaveText("one.jpg removed from the list");
  await expect(toast).toBeEmpty({ timeout: 6000 });
  await button(page, "Remove from list").click();
  await expect(button(page, "Choose files")).toBeFocused();
  await expect(toast).toBeEmpty();
});

for (const [name, width, height] of [["phone", 390, 844], ["phone on its side", 844, 390], ["tablet", 768, 1024], ["tablet on its side", 1024, 768]]) {
  test("layout fits a " + name, async ({ page }) => {
    await page.setViewportSize({ width, height });
    await layout(page);
    await upload(page, [file("one.jpg"), file("two.png", ai, "image/png")]);
    await expect(button(page, "Download 2 cleaned images")).toBeVisible();
    await layout(page);
    const picture = await page.locator("#detail .frame").boundingBox();
    const verdict = await page.locator("#detail .verdicts").boundingBox();
    if (width > 640) expect(verdict.x).toBeGreaterThan(picture.x + picture.width);
    else expect(picture.height).toBeLessThan(height / 3);

    // Switching versions must not move any control. On phones the text above the other buttons can change length.
    const controls = page.locator("#detail").locator(width > 640 ? ".switch, .button, .actions button" : ".switch");
    const positions = () => controls.evaluateAll(nodes => nodes.map(n => Math.round(n.getBoundingClientRect().top + scrollY)));
    const preview = () => page.locator("#detail .frame img").evaluate(async n => { await n.decode(); });
    await preview();
    const before = await positions();
    expect(before.length).toBeGreaterThan(width > 640 ? 3 : 0);
    if (width <= 640) {
      const gap = await page.locator("#detail").evaluate((n) => n.querySelector(".picture > .button").getBoundingClientRect().top - n.querySelector(".verdict p:last-of-type").getBoundingClientRect().bottom);
      expect(gap).toBeLessThan(32);
    }
    await page.locator("#detail .switch").getByText("Cleaned").click();
    await expect(page.getByRole("heading", { name: "Metadata removed" })).toBeVisible();
    await preview();
    expect(await positions()).toEqual(before);
  });
}

test("summary and wording never claim more than was checked", async ({ page }) => {
  await upload(page, file("notes.jpg", Buffer.from("plain text")));
  await expect(title(page)).toHaveText("No images could be checked");

  // Added files are selected, so their result is on screen.
  const inner = `<image href="data:image/avif;base64,AAAA" width="9" height="9"/>`;
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9">${inner}</svg>`;
  await upload(page, file("album.svg", Buffer.from(svg), "image/svg+xml"));
  await expect(page.getByRole("heading", { name: "album.svg" })).toBeVisible();
  await page.locator("#detail").getByText("Cleaned", { exact: true }).click();
  await expect(page.getByText("Images inside this SVG may still hold hidden data")).toBeVisible();
  await page.evaluate(() => { window.print = () => {}; });
  await button(page, /^Export PDF/).click();
  await expect(page.locator("#paper")).toContainText("embedded images that GoMetaWipe could not clean");
  await expect(page.getByText("Metadata removed")).toHaveCount(0);

  // Data after the end of a JPEG belongs to no known field.
  await upload(page, file("photo.jpg"));
  await expect(link(page)).toBeVisible();
  const { readFile } = await import("node:fs/promises");
  const clean = await readFile(await (await download(page)).path());
  await button(page, "Start over").click();
  await upload(page, file("trailer.jpg", Buffer.concat([clean, Buffer.from("private note")])));
  await expect(title(page)).toHaveText("1 of 1 image contains removable metadata");
  await expect(page.getByText("could not identify this data")).toBeVisible();
});

test("PDF export prints only the report", async ({ page }) => {
  await page.addInitScript(() => { window.print = () => { window.printed = document.title; }; });
  await page.goto("./");
  await upload(page, "../dist/samples/photo.jpg");
  await expect(page.getByText("The PDF and JSON include the location.")).toBeVisible();
  await button(page, "Export PDF").click();
  await expect.poll(() => page.evaluate(() => window.printed)).toBe("photo.jpg analysis report");
  await page.emulateMedia({ media: "print" });
  const paper = page.locator("#paper");
  await expect(paper).toBeVisible();
  await expect(paper.getByRole("img", { name: "Picture in photo.jpg" })).toBeVisible();
  expect(await paper.locator("header .logo").first().evaluate((n) => n.naturalWidth)).toBeGreaterThan(0);
  await expect(page.locator("main")).toBeHidden();
  await expect(paper.locator("tr", { hasText: "Camera model" })).toHaveText("Camera modeliPhone 6 PlusRemoved");
  await expect(paper.locator("tr", { hasText: "SHA-256" }).locator("td")).toHaveText([/^[0-9a-f]{64}$/, /^[0-9a-f]{64}$/]);
  // The next action clears it, so nothing about the file stays behind.
  await page.keyboard.press("Tab");
  await expect(paper).toBeEmpty();
  await expect(page).toHaveTitle(/^(?!photo)/);
  await page.emulateMedia({ media: "screen" });
  await button(page, "Export PDF").click();
  await expect(paper).not.toBeEmpty();
  await page.evaluate(() => dispatchEvent(new Event("afterprint")));
  await expect(paper).toBeEmpty();
});

test("PDF export names the type of a file without a picture", async ({ page }) => {
  await page.addInitScript(() => { window.print = () => {}; });
  await page.goto("./");
  await upload(page, "../dist/samples/ai-music.wav");
  await button(page, /^Export PDF/).click();
  await page.emulateMedia({ media: "print" });
  await expect(page.locator("#paper figcaption")).toHaveText(/^WAV audio file, /);
});

test("every PDF page has a header, the date and its number, and none of a long value is cut off", async ({ page, browserName }) => {
  await page.addInitScript(() => { window.print = () => {}; });
  await page.goto("./");
  const words = Array.from({ length: 150 }, (_, i) => i).join(" ");
  await upload(page, file("long.png", withChunk(`tEXtparameters\0${words}`), "image/png"));
  await button(page, /^Export PDF/).click();
  const sheets = page.locator("#paper .sheet");
  await expect(sheets.first()).toBeAttached();
  const count = await sheets.count();
  expect(count).toBeGreaterThan(1);
  // Only Chromium can make a PDF in tests. A page too many would be a blank one.
  if (browserName === "chromium") {
    for (const options of [{ format: "A4" }, { format: "Letter" }, { format: "A4", landscape: true }]) {
      const pdf = await page.pdf({ ...options, preferCSSPageSize: true });
      expect(pdf.toString("latin1").match(/\/Type\s*\/Page\b/g)).toHaveLength(count);
      await expect(sheets).toHaveCount(0); // printing is over, so the report is gone
      await button(page, /^Export PDF/).click();
      await expect(sheets).toHaveCount(count);
    }
  }
  for (let i = 0; i < count; i++) {
    await expect(sheets.nth(i).locator("header")).toHaveText("long.png");
    await expect(sheets.nth(i).locator("footer")).toHaveText(new RegExp(`^GoMetaWipe Report, .*\\d{4}.*Page ${i + 1} of ${count}$`));
  }
  expect(await page.locator(".sheet-body").evaluateAll((all) => all.filter((b) => b.scrollHeight > b.clientHeight + 1).length)).toBe(0);
  const printed = await page.locator("#paper tbody tr td:nth-child(2)").evaluateAll((cells) => cells.map((c) => c.textContent).join(""));
  expect(printed).toContain(words);
});

test("a report that nearly fits one PDF page is not spread over two", async ({ page }) => {
  await page.addInitScript(() => { window.print = () => {}; });
  await page.goto("./");
  for (const n of [1, 2, 3, 4, 6, 8, 12]) {
    const info = Buffer.concat(["INAM", "IART", "ICMT", "IGNR", "ISFT", "ICRD", "ICOP", "IPRD", "ISRC", "ITCH", "IENG", "IKEY"].slice(0, n).map((id) => Buffer.from(`${id}\x04\0\0\0text`)));
    const chunk = (id, data) => { const size = Buffer.alloc(4); size.writeUInt32LE(data.length); return Buffer.concat([Buffer.from(id), size, data]); };
    const format = Buffer.from("0100010044ac000088580100020010 00".replace(" ", ""), "hex");
    const wav = chunk("RIFF", Buffer.concat([Buffer.from("WAVE"), chunk("fmt ", format), chunk("LIST", Buffer.concat([Buffer.from("INFO"), info])), chunk("data", Buffer.alloc(400))]));
    await upload(page, file(`sound${n}.wav`, wav, "audio/wav"));
    await button(page, /^Export PDF/).click();
    await expect(page.locator("#paper .name")).toHaveText(`sound${n}.wav`);
    // Fitting the report on fewer pages must not lose any findings.
    const found = await page.locator("#detail .group dl > div").filter({ hasText: "text" }).count();
    expect(found).toBeGreaterThan(0);
    await expect(page.locator("#paper td").filter({ hasText: /^text$/ })).toHaveCount(found);
    const used = await page.locator(".sheet-body").evaluateAll((all) => all.map((b) => (b.lastElementChild.getBoundingClientRect().bottom - b.getBoundingClientRect().top) / b.clientHeight));
    expect(used.length === 1 || used.at(-1) > .15, `${n} fields: ${used}`).toBe(true);
    await button(page, "Start over").click();
  }
});

test("a very long field name does not run off its PDF page", async ({ page }) => {
  await page.addInitScript(() => { window.print = () => {}; });
  await page.goto("./");
  const text = Buffer.from(`\0${"W".repeat(2000)}\0value`);
  const size = (n) => Buffer.from([n >> 21 & 127, n >> 14 & 127, n >> 7 & 127, n & 127]);
  const tag = Buffer.concat([Buffer.from("ID3\x04\0\0"), size(text.length + 10), Buffer.from("TXXX"), size(text.length), Buffer.alloc(2), text]);
  const frame = Buffer.concat([Buffer.from([0xff, 0xfb, 0x90, 0]), Buffer.alloc(413)]);
  await upload(page, file("long.mp3", Buffer.concat([tag, frame, frame, frame]), "audio/mpeg"));
  await layout(page);
  await button(page, /^Export PDF/).click();
  await expect(page.locator("#paper .sheet").first()).toBeAttached();
  expect(await page.locator("#paper").evaluate((n) => n.textContent.includes("W".repeat(100)))).toBe(true);
  expect(await page.locator(".sheet-body").evaluateAll((all) => all.map((b) => b.scrollHeight - b.clientHeight).filter((n) => n > 1))).toEqual([]);
});
