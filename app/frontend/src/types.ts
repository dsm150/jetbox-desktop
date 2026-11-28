export type Screen =
  | "nobox" | "ready" | "switch" | "progress" | "home"
  | "choose-exit" | "other-vpn" | "service-missing" | "error" | "login" | "account-deleted";

/** Экран входа по рабочей почте (controller.LoginState). */
export interface Login {
  /** "email" | "code"; "" — экрана нет. */
  step: string;
  email: string;
  /** invalid | unavailable | too-many | bad-code | no-attempts | expired | used | device-limit | not-available | try-again */
  error: string;
  attemptsLeft: number;
  /** unix-секунды: раньше «Прислать новый код» не работает. */
  resendAt: number;
  sending: boolean;
  verifying: boolean;
}

export interface Panel {
  serviceUp: boolean;
  /** Состояние службы как есть (Idle, Connecting, Connected, NeedsLogin…); "" — служба не отвечает. */
  serviceState: string;
  connected: boolean;
  relayed: boolean;
  sinceUnix: number;
  rxBytes: number;
  txBytes: number;
  /** «До дома», мс; -1 — не мерили или выхода нет: плитка скрыта. */
  homeMs: number;
  needsLink: boolean;
  /** Выход, включённый в службе сейчас; "" — нет или неизвестно. */
  exit: string;
  /** Служба подключена без выхода — «только сети». */
  noExit: boolean;
  /** Выход выбран, а его пир не поднялся за 15 с — «Выход не отвечает». */
  exitDown: boolean;
  /** Выходов больше одного — ссылка «Сменить». */
  canChangeExit: boolean;
  /** Проверка «DNS мимо JetBox»: "bypass" — капсула; "ok", "old-box", "no-answer", "skipped" (без выхода), "" — ничего. */
  dns: string;
}

/** «Напишите нам» («Помощь» в трее и «Настройках»). */
export interface Help {
  open: boolean;
  sending: boolean;
  /** Ушло в чат поддержки Кабинета; promise — обещание срока ответа (пусто — текст по умолчанию). */
  sent: boolean;
  promise: string;
  /** Ушли в письмо: почтовая программа открыта (mailFailed — не открылась). */
  mail: boolean;
  mailFailed: boolean;
  address: string;
  /** "rate-limited" | "too-long" | "empty" | "" */
  error: string;
  retryAt: number;
  /** Ровно тот текст, что уйдёт. */
  diagnostics: string;
}

export interface ExitCandidate {
  id: string;
  /** Ядро включило его сейчас. */
  active: boolean;
}

export interface State {
  /** Растёт с каждым изменением; окно не показывает состояние старше уже показанного. */
  seq: number;
  lang: "ru" | "en";
  version: string;
  screen: Screen;
  stage: string;
  boxName: string;
  linkBoxName: string;
  /** Экран замены: ссылка той же коробки с новым ключом («обновим подключение»). */
  host: string;
  keyMask: string;
  exitName: string;
  /** В коробке запомнено «без выхода — только сети». */
  noExit: boolean;
  /** «Подключаться автоматически» — из коробки; без коробки false (строка скрыта). */
  autoConnect: boolean;
  /** «Запускать JetBox при входе»: supported=false — ОС этого не умеет (или JetBox поставлен не установщиком), строка скрыта. */
  autostart: { supported: boolean; enabled: boolean };
  candidates: ExitCandidate[] | null;
  errorKind: string;
  /** На каком действии отказ: connect | reconnect | disconnect | choose-exit | forget | sign-out | delete-account. */
  errorOp: string;
  errorDetail: string;
  canRetry: boolean;
  otherVpn: string;
  busy: boolean;
  panel: Panel;
  /** Вход по рабочей почте есть. */
  loginAvailable: boolean;
  login: Login;
  /** Вход был по почте: «Выйти» отзывает компьютер в Кабинете, «Удалить аккаунт» — в приложении. */
  hasAppToken: boolean;
  /** Адрес поддержки из отказа «единственный владелец». */
  support: string;
  help: Help;
}
