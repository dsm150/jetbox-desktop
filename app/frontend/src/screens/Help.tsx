import { useEffect, useState } from "react";
import { send } from "../bridge";
import { t } from "../i18n";
import type { State } from "../types";
import { Page, Section, SwitchRow } from "./Page";

// «Напишите нам» (спека «Помощь» §2): текст, «Приложить диагностику», «Отправить»; ниже —
// раскрывающийся «Что входит в диагностику» с ровно тем текстом, что уйдёт. С токеном входа
// по почте — в чат поддержки Кабинета, иначе — письмом (почтовая программа ОС).
export function Help({ s }: { s: State }) {
  const h = s.help;
  const [text, setText] = useState("");
  const [attach, setAttach] = useState(true);
  const [open, setOpen] = useState(false);
  const [copied, setCopied] = useState(false);
  const now = useSeconds(h.error === "rate-limited" && h.retryAt > 0);
  const close = () => send("closeHelp");
  const copy = () => {
    send("copyDiagnostics");
    setCopied(true);
  };
  useEffect(() => {
    if (!copied) return;
    const id = setTimeout(() => setCopied(false), 2000);
    return () => clearTimeout(id);
  }, [copied]);

  if (h.sent || h.mail) {
    return (
      <Page title={t(s.lang, "help.title")} close={{ label: t(s.lang, "help.done"), onClick: close }}>
        <div className="help-done" role="status">
          <p>
            {h.sent
              ? h.promise || t(s.lang, "help.sent")
              : t(s.lang, h.mailFailed ? "help.mailFailed" : "help.mail", h.address)}
          </p>
          {h.mail && h.diagnostics && (
            <button className="link left" onClick={copy}>{t(s.lang, copied ? "help.copied" : "help.copy")}</button>
          )}
        </div>
      </Page>
    );
  }

  const left = h.retryAt > 0 ? Math.max(0, h.retryAt - now) : 0;
  const err =
    h.error === "rate-limited"
      ? h.retryAt > 0 && left > 0
        ? t(s.lang, "help.err.rate-limited", String(left))
        : h.retryAt > 0 ? "" : t(s.lang, "help.err.rate-limitedNoTime")
      : h.error
        ? t(s.lang, `help.err.${h.error}`)
        : "";
  return (
    <Page title={t(s.lang, "help.title")} close={{ label: t(s.lang, "common.close"), onClick: close, disabled: h.sending }}>
      <div className="help-form">
      <label className="field help-field">
        {t(s.lang, "help.field")}
        <textarea
          value={text}
          maxLength={4000}
          rows={5}
          autoFocus
          disabled={h.sending}
          aria-invalid={h.error === "empty" || h.error === "too-long" || undefined}
          onChange={(e) => setText(e.target.value)}
        />
      </label>
      {err && <p className="field-error" role="alert">{err}</p>}
      <Section>
        <SwitchRow label={t(s.lang, "help.attach")} on={attach} disabled={h.sending} onChange={setAttach} />
      </Section>
      <button
        className="primary"
        disabled={h.sending || !text.trim() || (h.error === "rate-limited" && left > 0)}
        onClick={() => send("sendHelp", (attach ? "1" : "0") + text)}
      >
        {t(s.lang, h.sending ? "help.sending" : "help.send")}
      </button>
      <button className="link left" aria-expanded={open} onClick={() => setOpen(!open)}>
        {t(s.lang, "help.what")}
      </button>
      {open && (
        <>
          <p className="muted help-note">{t(s.lang, "help.whatNote")}</p>
          <pre className="details selectable help-diag">{h.diagnostics}</pre>
          <button className="link left" onClick={copy}>{t(s.lang, copied ? "help.copied" : "help.copy")}</button>
        </>
      )}
      </div>
    </Page>
  );
}

/** Секунды unix, раз в секунду, пока идёт отсчёт «повторите через». */
function useSeconds(ticking: boolean): number {
  const [now, setNow] = useState(Math.floor(Date.now() / 1000));
  useEffect(() => {
    if (!ticking) return;
    setNow(Math.floor(Date.now() / 1000));
    const id = setInterval(() => setNow(Math.floor(Date.now() / 1000)), 1000);
    return () => clearInterval(id);
  }, [ticking]);
  return now;
}

/** Капсула «DNS идёт мимо JetBox» и «Как исправить» (спека §3) — на доме при «Под защитой». */
export function DnsBypass({ s }: { s: State }) {
  const [fix, setFix] = useState(false);
  if (!s.panel.connected || s.panel.dns !== "bypass") return null;
  const mac = /Macintosh|Mac OS X/.test(navigator.userAgent);
  const items = mac ? ["dns.fix.mac1", "dns.fix.mac2", "dns.fix.browser"] : ["dns.fix.win1", "dns.fix.browser"];
  return (
    <div className="dns-warn" role="status">
      <p className="dns-warn-text">{t(s.lang, "dns.bypass")}</p>
      <button className="link inline" aria-expanded={fix} onClick={() => setFix(!fix)}>{t(s.lang, "dns.fix")}</button>
      {fix && (
        <div className="dns-fix">
          <p>{t(s.lang, "dns.fix.intro")}</p>
          <ul>{items.map((k) => <li key={k}>{t(s.lang, k)}</li>)}</ul>
          <p className="muted">{t(s.lang, "dns.fix.after")}</p>
        </div>
      )}
    </div>
  );
}
