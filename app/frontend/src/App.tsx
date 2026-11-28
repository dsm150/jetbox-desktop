import { useEffect, useRef, useState } from "react";
import { onState, send } from "./bridge";
import type { State } from "./types";
import { NoBox, Ready } from "./screens/Onboarding";
import { Progress } from "./screens/Progress";
import { Home } from "./screens/Home";
import { AccountDeleted, ChooseExit, ErrorScreen, OtherVPN, ServiceMissing, SwitchBox } from "./screens/Dialogs";
import { Login } from "./screens/Login";
import { About } from "./screens/About";
import { Settings } from "./screens/Settings";
import { Help } from "./screens/Help";

export default function App() {
  const [s, setS] = useState<State | null>(null);
  // Настройки и «О программе» — страницы поверх дома и «не подключён», как у мобильных.
  const [page, setPage] = useState<"settings" | "about" | null>(null);
  const lastSeq = useRef<number | null>(null);

  useEffect(() => {
    // События могут прийти не по порядку (ответ на hello и рассылка контроллера):
    // показываем только состояние новее уже показанного.
    const off = onState((next) => {
      if (lastSeq.current !== null && next.seq <= lastSeq.current) return;
      lastSeq.current = next.seq;
      setS(next);
    });
    send("hello");
    return off;
  }, []);

  useEffect(() => {
    if (s) document.documentElement.lang = s.lang;
  }, [s?.lang]);

  // Страницы живут только поверх дома и «не подключён»: ушли с них (ссылка, ошибка,
  // выбор выхода) — страница закрывается, иначе по возвращении домой окно снова откроется на ней.
  const pageAllowed = s?.screen === "home" || s?.screen === "nobox";
  useEffect(() => {
    if (!pageAllowed) setPage(null);
  }, [pageAllowed]);

  if (!s) return <div className="screen" />;
  // «Напишите нам» — поверх дома, «не подключён», входа и «служба не отвечает» (открывается и из
  // трея). Пришла ссылка, ошибка, выбор выхода — они важнее: «Помощь» вернётся, когда закроются.
  const helpOver = ["home", "nobox", "login", "service-missing", "account-deleted"].includes(s.screen);
  if (s.help.open && helpOver) return <Help s={s} />;
  if (page === "about" && pageAllowed) return <About s={s} onBack={() => setPage("settings")} />;
  if (page === "settings" && pageAllowed) {
    return <Settings s={s} onClose={() => setPage(null)} onAbout={() => setPage("about")} />;
  }

  switch (s.screen) {
    case "nobox":
      return <NoBox s={s} onSettings={() => setPage("settings")} />;
    case "ready":
      return <Ready s={s} />;
    case "switch":
      return <SwitchBox s={s} />;
    case "progress":
      return <Progress s={s} />;
    case "home":
      return <Home s={s} onSettings={() => setPage("settings")} />;
    case "choose-exit":
      return <ChooseExit s={s} />;
    case "other-vpn":
      return <OtherVPN s={s} />;
    case "service-missing":
      return <ServiceMissing s={s} />;
    case "error":
      return <ErrorScreen s={s} />;
    case "login":
      return <Login s={s} />;
    case "account-deleted":
      return <AccountDeleted s={s} />;
  }
}
