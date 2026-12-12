fetch("runtime.json", { cache: "no-store" })
  .then((response) => response.ok ? response.json() : null)
  .then((state) => {
    if (!state) return;
    if (/^https:\/\/(?:[0-9]{1,3}\.){3}[0-9]{1,3}:17411$/.test(state.android)) {
      const entry = document.getElementById("android-address");
      entry.querySelector("code").textContent = state.android;
      entry.hidden = false;
    }
    if (!/^https:\/\/(?:[A-Za-z0-9-]+\.)+[A-Za-z0-9-]+:17411$/.test(state.browser)) return;
    const link = document.getElementById("library-link");
    link.href = state.browser;
    link.hidden = false;
    document.getElementById("browser-setup").hidden = true;
    location.replace(state.browser);
  })
  .catch(() => {});
