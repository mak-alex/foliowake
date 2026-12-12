const openLink = document.getElementById("invitation-open");
const errorMessage = document.getElementById("invitation-error");
const download = document.getElementById("invitation-download");
const install = document.getElementById("invitation-install");

function inviteQuery(fragment, hostname) {
  if (fragment.length > 512) return null;
  const query = new URLSearchParams(fragment.slice(1));
  const invite = query.get("invite") || "";
  const pin = query.get("pin") || "";
  const server = query.get("server") || "";
  const endpoint = /^https:\/\/((?:[0-9]{1,3}\.){3}[0-9]{1,3}):([1-9][0-9]{0,4})$/.exec(server);
  if ([...query].length !== 3 || !/^[A-Za-z0-9_-]{42}[AEIMQUYcgkosw048]$/.test(invite) ||
      !/^[A-Fa-f0-9]{64}$/.test(pin) || !endpoint || endpoint[1] !== hostname || Number(endpoint[2]) > 65535) return null;
  return new URLSearchParams({ invite, pin, server }).toString();
}

function showInvitation() {
  const query = inviteQuery(location.hash, location.hostname);
  errorMessage.hidden = Boolean(query);
  openLink.hidden = !query;
  if (query) {
    openLink.href = `intent://device?${query}#Intent;scheme=libreshelf;package=org.libreshelf.android;end`;
  } else {
    openLink.removeAttribute("href");
  }
}

showInvitation();
window.addEventListener("hashchange", showInvitation);
fetch(download.href, { method: "HEAD", cache: "no-store", redirect: "error", credentials: "omit" }).then(response => {
  if (!response.ok) {
    download.hidden = true;
    install.textContent = "Если LibreShelf ещё не установлен, попросите владельца библиотеки предоставить APK.";
  }
}).catch(() => {});
