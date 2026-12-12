fetch("runtime.json", { cache: "no-store" })
  .then((response) => response.ok ? response.json() : null)
  .then((state) => {
    if (!state) return;
    const androidAddress = /^https:\/\/(?:[0-9]{1,3}\.){3}[0-9]{1,3}:17411$/.test(state.android);
    if (androidAddress) {
      const entry = document.getElementById("android-address");
      entry.querySelector("code").textContent = state.android;
      entry.hidden = false;
    }
    const lanAddress = androidAddress && state.browser === state.android.replace(/^https:/, "http:").replace(/:17411$/, ":17410");
    const secureAddress = /^https:\/\/(?:[A-Za-z0-9-]+\.)+[A-Za-z0-9-]+:17411$/.test(state.browser);
    if (!lanAddress && !secureAddress) return;
    const link = document.getElementById("library-link");
    link.href = state.browser;
    link.hidden = false;
    document.getElementById("browser-setup").hidden = true;
    location.replace(state.browser);
  })
  .catch(() => {});
