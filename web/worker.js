// engine.js runs this file after wasm_exec.js, in a blob worker. The first
// message is the compiled processor. Each later one is file bytes, or a File for a video, M4A, WAV, AIFF or FLAC.
const fatal = () => self.postMessage({ fatal: true });
let ready;

async function start(module) {
  const go = new Go();
  go.run(await WebAssembly.instantiate(module, go.importObject)).then(fatal, fatal);
  return go;
}

self.onmessageerror = fatal;
self.onmessage = async ({ data }) => {
  if (!ready) {
    ready = start(data);
    ready.catch(fatal);
    return;
  }
  try {
    const go = await ready;
    const stream = data instanceof Blob;
    const result = stream ? self.processVideo(data, progress => self.postMessage({ progress })) : self.processData(new Uint8Array(data));
    if (go.exited) return;
    if (result.error) return self.postMessage(result);
    result.report = JSON.parse(result.report);
    result.remaining = JSON.parse(result.remaining);
    self.postMessage(result, stream ? [] : [result.clean.buffer]);
  } catch {
    fatal();
  }
};
