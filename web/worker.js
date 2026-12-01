/* The Go runtime ships under its upstream BSD license in web/go/LICENSE. */
importScripts('./go/wasm_exec.js');
let boot;
function engine() {
  if (!boot)
    boot = (async () => {
      const runtime = new Go();
      const response = await fetch('./queueweave.wasm');
      if (!response.ok) throw Error('无法读取 WebAssembly 模型。');
      const ready = new Promise((resolve) => {
        self.queueWeaveReady = resolve;
      });
      let inst;
      if (
        response.headers.get('Content-Type')?.split(';')[0] === 'application/wasm' &&
        WebAssembly.instantiateStreaming
      ) {
        inst = await WebAssembly.instantiateStreaming(response, runtime.importObject);
      } else {
        inst = await WebAssembly.instantiate(await response.arrayBuffer(), runtime.importObject);
      }
      await Promise.race([
        ready,
        runtime.run(inst.instance).then(() => {
          throw Error('Go 模型提前退出。');
        }),
      ]);
    })();
  return boot;
}
self.onmessage = async ({ data }) => {
  try {
    await engine();
    const result = JSON.parse(self.queueWeaveRun(data.operation, JSON.stringify(data.value ?? {})));
    self.postMessage({ id: data.id, ...result });
  } catch (error) {
    self.postMessage({ id: data.id, ok: false, error: String(error?.message || error) });
  }
};
