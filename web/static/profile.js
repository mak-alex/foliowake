import { escapeHTML as esc, localizeAPIError } from "./core.js";

export async function profileRequest(path, body, tr) {
  const response = await fetch("/api/v1/auth/" + path, {
    method: body === undefined ? "GET" : "POST",
    credentials: "same-origin",
    cache: "no-store",
    headers: body === undefined ? {} : {
      "Content-Type": "application/json",
      "X-LibreShelf-Client": "web",
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const value = await response.json().catch(() => null);
  if (response.ok) return value;
  const detail = value?.error || response.statusText;
  let message = detail;
  if (tr) {
    message = localizeAPIError({ ...value, error: detail }, tr);
    switch (value?.code) {
      case "invalid_credentials":
        message = tr("Проверьте никнейм, почту, пароль или код.", "Check your nickname, email, password, or code.",
          "Лақап ат, электрондық пошта, құпиясөз немесе кодты тексеріңіз.");
        break;
      case "too_many_attempts":
        message = tr("Слишком много попыток входа. Повторите через минуту.", "Too many sign-in attempts. Try again in a minute.",
          "Кіру әрекеті тым көп. Бір минуттан кейін қайталаңыз.");
        break;
      case "auth_unavailable":
        message = tr("Служба входа временно недоступна.", "Sign-in is temporarily unavailable.",
          "Кіру қызметі уақытша қолжетімсіз.");
        break;
      case "upgrade_required":
        message = tr("Для входа откройте HTTPS-адрес сервера.", "Open the server’s HTTPS address to sign in.",
          "Есептік жазбаны пайдалану үшін сервердің HTTPS мекенжайын ашыңыз.");
        break;
      case "invalid_request":
        if (path === "register") {
          message = tr(message, "Could not create your account. Check the invitation and the details you entered.",
            "Тіркелу мүмкін болмады. Шақыруды және енгізілген деректерді тексеріңіз.");
        }
        if (path.startsWith("totp/")) {
          message = tr(message, "Could not verify your identity. Check your password or code.",
            "Растау мүмкін болмады. Құпиясөзіңізді немесе кодты тексеріңіз.");
        }
        break;
    }
  }
  const error = new Error(message);
  error.detail = detail;
  error.code = value?.code;
  error.status = response.status;
  throw error;
}

function field(label, name, type = "text", options = "", value = "") {
  return `<label class="field"><span>${esc(label)}</span><input name="${name}" type="${type}" value="${esc(value)}" ${options}></label>`;
}

function action(name, text) {
  return `<button class="btn outline" type="button" data-action="${name}"><span>${esc(text)}</span></button>`;
}

const codeField = (tr) => field(tr("Одноразовый код", "One-time code", "Бір реттік код"), "code", "text",
  'inputmode="numeric" autocomplete="one-time-code" pattern="[0-9]{6}" required');

export function generateProfilePassword() {
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_";
  return Array.from(crypto.getRandomValues(new Uint8Array(24)), (n) => alphabet[n & 63]).join("");
}

export function profileSignInFields(mode, tr, invite) {
  if (mode === "register") {
    return field(tr("Приглашение", "Invitation", "Шақыру"), "invite", "text", 'autocomplete="off" spellcheck="false" required', invite) +
      field(tr("Никнейм", "Nickname", "Лақап ат"), "nickname", "text", 'autocomplete="username" minlength="2" maxlength="32" required') +
      field(tr("Почта", "Email", "Электрондық пошта"), "email", "email", 'autocomplete="email" required') +
      field(tr("Пароль", "Password", "Құпиясөз"), "password", "password", 'autocomplete="new-password" maxlength="512" required', generateProfilePassword()) +
      `<label class="check"><input type="checkbox" data-profile-password><span>${esc(tr("Показать пароль", "Show password", "Құпиясөзді көрсету"))}</span></label>` +
      action("profile-show-login", tr("У меня уже есть учётная запись", "I already have an account", "Есептік жазбам бар"));
  }
  if (mode === "totp") return codeField(tr);
  return field(tr("Никнейм или почта", "Nickname or email", "Лақап ат немесе электрондық пошта"), "login", "text", 'autocomplete="username" required') +
    field(tr("Пароль", "Password", "Құпиясөз"), "password", "password", 'autocomplete="current-password" required') +
    `<div class="row wrap">${action("profile-show-register", tr("По приглашению", "Use an invitation", "Шақыру арқылы тіркелу"))}
      ${action("profile-show-token", tr("Вход по токену", "Sign in with a token", "Токен арқылы кіру"))}</div>`;
}

export function profilePanel(tr, profile, android, control) {
  const enabled = profile?.two_factor;
  const actionLabel = enabled
    ? tr("Отключить двухфакторную защиту", "Disable two-factor authentication", "Екі факторлы қорғауды өшіру")
    : tr("Включить двухфакторную защиту", "Enable two-factor authentication", "Екі факторлы қорғауды қосу");
  const signIn = android
    ? tr("Введите никнейм или почту и пароль. При первом входе в домашней сети профиль создастся автоматически.", "Enter your nickname or email and password. Your profile is created on first sign-in on your home network.", "Лақап атыңызды немесе электрондық поштаңызды және құпиясөзіңізді енгізіңіз. Үй желісінде алғаш кіргенде профиліңіз автоматты түрде жасалады.")
    : tr("Для входа используйте никнейм или почту. Для регистрации попросите владельца создать приглашение в настройках сервера.", "Sign in with your nickname or email. Ask the owner to create an invitation in server settings to register.", "Лақап атыңыз немесе электрондық поштаңыз арқылы кіріңіз. Тіркелу үшін кітапхана иесінен сервер баптауларында шақыру жасауын сұраңыз.");
  const content = profile?.device ? `<p><strong>${esc(profile.nickname)}</strong></p><p class="muted">${esc(tr("Личный профиль этого устройства подключён по приглашению.", "This device’s own profile is connected by invitation.", "Бұл құрылғының жеке профилі шақыру арқылы қосылған."))}</p>`
    : profile?.id && profile.id !== "owner" ? `<p><strong>${esc(profile.nickname)}</strong><br>${esc(profile.email)}</p>
    <div class="row wrap">${control("profile-totp", actionLabel, "key", "outline")}
    ${android ? "" : control("profile-logout", tr("Выйти", "Sign out", "Шығу"), "", "ghost")}</div>`
    : `<p class="muted">${esc(signIn)}</p>
      ${profile?.id === "owner" ? `<p class="muted">${esc(tr("Сейчас открыт профиль владельца по токену.", "The owner profile is currently connected with a token.", "Иесінің профилі токен арқылы қосылған."))}</p>` : ""}
      ${android ? `<a class="btn primary" href="/android/account">${esc(tr("Войти или создать учётную запись", "Sign in or create an account", "Кіру немесе есептік жазба жасау"))}</a>`
        : control("profile-sign-in", tr("Войти или создать учётную запись", "Sign in or create an account", "Кіру немесе есептік жазба жасау"), "key", "primary")}`;
  const indexes = !android && profile?.id && profile.id !== "owner" ? `<div class="row wrap">
    ${control("download-inpx", tr("Скачать личный индекс книг", "Download personal book index", "Кітаптардың жеке индексін жүктеп алу"), "download", "outline", 'data-kind="books"')}
    ${control("download-inpx", tr("Скачать личный индекс комиксов", "Download personal comics index", "Комикстердің жеке индексін жүктеп алу"), "download", "outline", 'data-kind="comics"')}
    </div>` : "";
  return `<section class="panel settings-section stack"><h3>${esc(tr("Учётная запись", "Account", "Есептік жазба"))}</h3>${content}${indexes}</section>`;
}

export function configureProfileTOTP(tr, profile, show, reload) {
  const passwordField = field(tr("Пароль", "Password", "Құпиясөз"), "password", "password", 'autocomplete="current-password" required');
  const title = tr("Двухфакторная защита", "Two-factor authentication", "Екі факторлы қорғау");
  const value = (data, key) => String(data.get(key) || "");
  if (profile.two_factor) {
    show(title, tr("Подтвердите отключение паролем и кодом.", "Confirm with your password and a code.", "Өшіруді құпиясөзбен және кодпен растаңыз."), passwordField + codeField(tr),
      async (data) => {
        await profileRequest("totp/disable", { password: value(data, "password"), code: value(data, "code") }, tr);
        await reload();
      }, tr("Отключить", "Disable", "Өшіру"));
    return;
  }
  show(title, tr("Подтвердите пароль.", "Confirm your password.", "Құпиясөзіңізді растаңыз."), passwordField, async (data) => {
    const setup = await profileRequest("totp/setup", { password: value(data, "password") }, tr);
    show(title, tr("Введите ключ в приложение-аутентификатор и подтвердите шестизначным кодом.", "Enter the key in your authenticator app and confirm with a six-digit code.", "Кілтті аутентификатор қолданбасына енгізіп, алты таңбалы кодпен растаңыз."),
      field(tr("Ключ настройки", "Setup key", "Баптау кілті"), "secret", "text", 'readonly spellcheck="false"', setup.secret) + codeField(tr), async (confirmation) => {
        await profileRequest("totp/enable", { code: value(confirmation, "code") }, tr);
        await reload();
      }, tr("Включить", "Enable", "Қосу"));
  }, tr("Продолжить", "Continue", "Жалғастыру"));
}
