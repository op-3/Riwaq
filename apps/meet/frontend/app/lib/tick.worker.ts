// A clock that keeps its pace while the page is in the background, where the browser slows the page's own timers.
let timer: ReturnType<typeof setInterval> | undefined;
self.onmessage = (e: MessageEvent<number>) => {
  clearInterval(timer);
  if (e.data) timer = setInterval(() => self.postMessage(0), e.data);
};
