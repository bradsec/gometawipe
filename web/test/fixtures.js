import { test as base, expect } from "@playwright/test";
import { crc32 } from "node:zlib";
import { readFileSync } from "node:fs";
import { readFile } from "node:fs/promises";
import { createServer } from "node:http";
import { once } from "node:events";
import { extname } from "node:path";

const root = new URL("../dist/", import.meta.url);
const types = {
  ".html": "text/html", ".css": "text/css", ".js": "text/javascript",
  ".wasm": "application/wasm", ".woff2": "font/woff2", ".svg": "image/svg+xml",
  ".ico": "image/x-icon", ".webmanifest": "application/manifest+json",
  ".jpg": "image/jpeg", ".png": "image/png", ".wav": "audio/wav",
};

export const test = base.extend({
  baseURL: async ({}, use) => {
    const server = createServer(async (req, res) => {
      const file = req.url.match(/^\/gometawipe\/((?:(?:fonts|samples|icons)\/)?[\w.-]*)$/)?.[1];
      const type = file === "" ? types[".html"] : types[extname(file ?? "")];
      if (!type) return res.writeHead(404).end();
      try {
        const bytes = await readFile(new URL(file || "index.html", root));
        res.writeHead(200, { "Content-Type": type }).end(bytes);
      } catch {
        res.writeHead(404).end();
      }
    });
    server.listen(0, "127.0.0.1");
    await once(server, "listening");
    try {
      await use(`http://127.0.0.1:${server.address().port}/gometawipe/`);
    } finally {
      server.close();
      server.closeAllConnections();
    }
  },
});

export { expect };
export const photo = readFileSync(new URL("samples/photo.jpg", root));
export const ai = readFileSync(new URL("samples/ai-image.png", root));
export const file = (name, buffer = photo, mimeType = "image/jpeg") => ({ name, buffer, mimeType });
export const button = (page, name) => page.getByRole("button", { name });
export const upload = (page, files) => page.locator('input[type=file]').setInputFiles(files);
export const link = page => page.getByRole("link", { name: "Download cleaned image" });

// withChunk returns the AI sample with one more chunk, given as its type and data.
export function withChunk(content) {
  const chunk = Buffer.from(content);
  const word = n => { const b = Buffer.alloc(4); b.writeUInt32BE(n); return b; };
  return Buffer.concat([ai.subarray(0, 33), word(chunk.length - 4), chunk, word(crc32(chunk)), ai.subarray(33)]);
}

export async function download(page, control = link(page)) {
  const [result] = await Promise.all([page.waitForEvent("download"), control.click()]);
  return result;
}
