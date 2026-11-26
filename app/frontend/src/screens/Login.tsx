import { useEffect, useState } from "react";
import { send } from "../bridge";
import { has, plural, t } from "../i18n";
import type { State } from "../types";
import { Mark } from "./Mark";

// Вход по рабочей почте — как EmailLoginForm/JetBoxEmailLogin Android 1.0.6: адрес → «Получить код» →
// код из 6 цифр → «Войти». Дальше — «Ваш JetBox» по ссылке из ответа Кабинета, как у ссылки из письма.
// Почта и код уходят в приложение командой; в журнал приложение их не пишет.
export function Login({ s }: { s: State }) {
  return s.login.step === "code" ? <CodeStep s={s} /> : <EmailStep s={s} />;
}

function EmailStep({ s }: { s: State }) {
  const l = s.login;
  const [email, setEmail] = useState(l.email);
  // Ошибка относится к отправленному адресу: правка поля её прячет.
  const [edited, setEdited] = useState(false);
  useEffect(() => setEdited(false), [l.error, l.sending]);
  const submit = () => {
    if (!l.sending && email.trim()) send("loginEmail", email.trim());
  };
  const error = !edited && l.error ? t(s.lang, `login.err.${l.error}`) : "";
  return (
    <form className="screen" onSubmit={(e) => { e.preventDefault(); submit(); }}>
      <Mark small />
      <h1>{t(s.lang, "login.title")}</h1>
      <p className="muted">{t(s.lang, "login.body")}</p>
      <label className="field">
        <span>{t(s.lang, "login.field")}</span>
        <input
          type="email"
          autoComplete="email"
          autoFocus
          spellCheck={false}
          placeholder={t(s.lang, "login.placeholder")}
          value={email}
          disabled={l.sending}
          aria-invalid={!!error}
          onChange={(e) => { setEmail(e.target.value); setEdited(true); }}
        />
      </label>
      {error && <p className="field-error" role="alert">{error}</p>}
      <div className="spacer" />
      <button type="submit" className="primary" disabled={l.sending || !email.trim()}>
        {t(s.lang, l.sending ? "login.sending" : "login.send")}
      </button>
      <button type="button" className="secondary" onClick={() => send("loginCancel")}>{t(s.lang, "common.cancel")}</button>
    </form>
  );
}

function codeError(s: State): string {
  const l = s.login;
  if (!l.error) return "";
  if (l.error === "bad-code" && l.attemptsLeft > 0) return plural(s.lang, "code.err.bad-code", l.attemptsLeft);
  if (has(`code.err.${l.error}`)) return t(s.lang, `code.err.${l.error}`);
  return t(s.lang, `login.err.${l.error}`);
}

function CodeStep({ s }: { s: State }) {
  const l = s.login;
  const [code, setCode] = useState("");
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000));
  useEffect(() => {
    const timer = setInterval(() => setNow(Math.floor(Date.now() / 1000)), 1000);
    return () => clearInterval(timer);
  }, []);
  // Неверный код — поле очищается для нового ввода.
  useEffect(() => {
    if (l.error) setCode("");
  }, [l.error, l.attemptsLeft]);
  const digits = code.replace(/\D/g, "");
  const dead = l.error === "expired" || l.error === "used" || l.error === "no-attempts";
  const busy = l.verifying || l.sending;
  const wait = l.resendAt - now;
  const submit = () => {
    if (!busy && !dead && digits.length === 6) send("loginCode", digits);
  };
  const error = codeError(s);
  return (
    <form className="screen" onSubmit={(e) => { e.preventDefault(); submit(); }}>
      <Mark small />
      <h1>{t(s.lang, "code.title")}</h1>
      <p className="muted">{t(s.lang, "code.body", l.email)}</p>
      <label className="field">
        <span>{t(s.lang, "code.field")}</span>
        <input
          className="code"
          inputMode="numeric"
          autoComplete="one-time-code"
          autoFocus
          maxLength={7}
          value={code}
          disabled={busy || dead}
          aria-invalid={!!error}
          onChange={(e) => setCode(e.target.value.replace(/[^\d\s-]/g, ""))}
        />
      </label>
      {error && <p className="field-error" role="alert">{error}</p>}
      <button
        type="button"
        className="link"
        disabled={busy || wait > 0}
        onClick={() => send("loginResend")}
      >
        {wait > 0 ? t(s.lang, "code.newIn", String(wait)) : t(s.lang, "code.new")}
      </button>
      <div className="spacer" />
      <button type="submit" className="primary" disabled={busy || dead || digits.length !== 6}>
        {t(s.lang, l.verifying ? "code.checking" : "code.submit")}
      </button>
      <button type="button" className="secondary" disabled={busy} onClick={() => send("loginChangeEmail")}>
        {t(s.lang, "login.change")}
      </button>
    </form>
  );
}
