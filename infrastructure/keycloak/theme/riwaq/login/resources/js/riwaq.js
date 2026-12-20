// Small improvements. Every page also works without them.

// A second click must not send the form twice. Coming back with the browser makes it usable again.
for (const el of document.querySelectorAll("[data-once]")) {
  el.addEventListener(el.tagName === "FORM" ? "submit" : "click", (e) => {
    if (el.dataset.sent) return e.preventDefault();
    el.dataset.sent = "1";
  });
}
addEventListener("pageshow", (e) => { if (e.persisted) for (const el of document.querySelectorAll("[data-sent]")) delete el.dataset.sent; });

const western = (s) => s.replace(/[٠-٩]/g, (d) => d.charCodeAt(0) - 0x660).replace(/[۰-۹]/g, (d) => d.charCodeAt(0) - 0x6f0);

// One real input, drawn as separate boxes, so that pasting, autofill and screen readers keep working.
for (const group of document.querySelectorAll("[data-code]")) {
  const input = group.querySelector("input"), digits = Number(group.dataset.code);
  const boxes = document.createElement("div");
  boxes.className = "boxes";
  boxes.setAttribute("aria-hidden", "true");
  boxes.append(...Array.from({ length: digits }, () => document.createElement("span")));
  input.parentElement.append(boxes);
  input.parentElement.classList.add("code");
  input.maxLength = digits;
  const draw = () => {
    const clean = western(input.value).replace(/\D/g, "").slice(0, digits);
    if (clean !== input.value) input.value = clean;
    [...boxes.children].forEach((b, i) => { b.textContent = clean[i] ?? ""; b.classList.toggle("now", i === Math.min(clean.length, digits - 1)); });
  };
  // Pasted codes may contain a space, which maxLength would cut.
  input.addEventListener("paste", (e) => { e.preventDefault(); input.value = western(e.clipboardData.getData("text")).replace(/\D/g, ""); draw(); });
  input.addEventListener("input", draw);
  draw();
}

const count = (s, re) => (s.match(re) ?? []).length;
const checks = {
  length: (s, n) => [...s].length >= n, digits: (s, n) => count(s, /\d/g) >= n,
  upperCase: (s, n) => count(s, /\p{Lu}/gu) >= n, lowerCase: (s, n) => count(s, /\p{Ll}/gu) >= n, specialChars: (s, n) => count(s, /[^\p{L}\p{N}]/gu) >= n,
};
for (const list of document.querySelectorAll("[data-rules-for]")) {
  const input = document.getElementById(list.dataset.rulesFor);
  const draw = () => {
    for (const li of list.children) {
      const met = checks[li.dataset.rule](input.value, Number(li.dataset.value));
      li.classList.toggle("met", met);
      li.firstElementChild.className = `i ${met ? "i-circle-check" : "i-circle-x"}`;
    }
  };
  input.addEventListener("input", draw);
  draw();
}

const textOf = (id) => {
  const el = document.getElementById(id);
  return el.tagName === "OL" ? [...el.children].map((li) => li.textContent.trim()).join("\n") : el.textContent.trim();
};
for (const button of document.querySelectorAll("[data-copy]")) {
  const label = button.querySelector("span"), before = label.textContent;
  button.addEventListener("click", async () => {
    await navigator.clipboard.writeText(textOf(button.dataset.copy));
    label.textContent = button.dataset.copied;
    setTimeout(() => { label.textContent = before; }, 2000);
  });
  if (!navigator.clipboard) button.hidden = true; // Only exists on HTTPS.
}
for (const button of document.querySelectorAll("[data-download]")) {
  button.addEventListener("click", () => {
    const link = document.createElement("a");
    link.href = URL.createObjectURL(new Blob([`${button.dataset.title}\n\n${textOf(button.dataset.download)}\n`], { type: "text/plain;charset=utf-8" }));
    link.download = button.dataset.filename;
    link.click();
    URL.revokeObjectURL(link.href);
  });
}
