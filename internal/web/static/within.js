"use strict";
// within runs a call that ends after ms, or with the signal of who asked.
// AbortSignal.timeout and AbortSignal.any do this too, but not in older browsers.
async function within(ms, signal, call) {
  const ends = new AbortController(), stop = () => ends.abort(signal.reason);
  const timer = setTimeout(() => ends.abort(new Error("no answer in time")), ms);
  if (signal?.aborted) stop();
  signal?.addEventListener("abort", stop);
  try {
    return await call(ends.signal);
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener("abort", stop);
  }
}
