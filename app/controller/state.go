// Package controller — экраны приложения JetBox поверх core/flow, без Wails.
package controller

// Screen — какой экран показывает окно.
type Screen string

const (
	ScreenNoBox          Screen = "nobox"
	ScreenReady          Screen = "ready"
	ScreenSwitch         Screen = "switch"
	ScreenProgress       Screen = "progress"
	ScreenHome           Screen = "home"
	ScreenChooseExit     Screen = "choose-exit"
	ScreenOtherVPN       Screen = "other-vpn"
	ScreenServiceMissing Screen = "service-missing"
	ScreenError          Screen = "error"
	// ScreenLogin — вход по рабочей почте: адрес, затем код из письма (State.Login).
	ScreenLogin Screen = "login"
	// ScreenAccountDeleted — «Аккаунт удалён» после account/delete.
	ScreenAccountDeleted Screen = "account-deleted"
)

// Действие, на котором случился отказ (State.ErrorOp): по нему окно выбирает
// заголовок ошибки, по ErrorKind — текст.
const (
	OpConnect    = "connect"     // «Подключить» по ссылке (и разбор ссылки)
	OpReconnect  = "reconnect"   // щит: включить защиту
	OpDisconnect = "disconnect"  // щит: выключить защиту
	OpChooseExit = "choose-exit" // выбор выхода
	OpForget     = "forget"      // «Выйти только на этом компьютере» (снятие с учёта службой)
	OpUninstall  = "uninstall"   // «Удалить JetBox…»
	// OpSignOut — «Выйти»: Кабинет не отозвал устройство (ErrorKind — вид отказа cabinetapi);
	// окно предлагает «Повторить» или «Выйти только на этом компьютере».
	OpSignOut = "sign-out"
	// OpDeleteAccount — «Удалить аккаунт» не прошло: LastOwner (State.Support) или сбой Кабинета.
	OpDeleteAccount = "delete-account"
)

// Ошибки экрана входа по почте (LoginState.Error) — как EmailLoginForm.Error/CodeError Android.
const (
	LoginErrInvalid      = "invalid"       // адрес не похож на почту или 422
	LoginErrUnavailable  = "unavailable"   // сеть, Кабинет не ответил или ответил не так
	LoginErrTooMany      = "too-many"      // 429
	LoginErrBadCode      = "bad-code"      // 401 bad_code (AttemptsLeft)
	LoginErrNoAttempts   = "no-attempts"   // 401 attempts_left=0 — нужен новый код
	LoginErrExpired      = "expired"       // 410 — нужен новый код
	LoginErrUsed         = "used"          // 410 reason=used — нужен новый код
	LoginErrDeviceLimit  = "device-limit"  // 409 device_limit
	LoginErrNotAvailable = "not-available" // 409 not_available
	LoginErrTryAgain     = "try-again"     // 502
)

// LoginState — экран входа по рабочей почте.
type LoginState struct {
	Step         string `json:"step"`  // "email" | "code"; пусто — экрана нет
	Email        string `json:"email"` // адрес, на который ушёл код (и для «Указать другой адрес»)
	Error        string `json:"error"` // LoginErr*; пусто — нет
	AttemptsLeft int    `json:"attemptsLeft"`
	ResendAt     int64  `json:"resendAt"` // unix-секунды: раньше «Прислать новый код» не работает
	Sending      bool   `json:"sending"`  // login/request в пути
	Verifying    bool   `json:"verifying"`
}

// Panel — панель дома.
type Panel struct {
	ServiceUp bool `json:"serviceUp"`
	// ServiceState — состояние службы как есть: Idle, Connecting, Connected,
	// NeedsLogin, LoginFailed, SessionExpired; пусто — служба не отвечает.
	ServiceState string `json:"serviceState"`
	// Connected — «Под защитой»: служба и management Connected, выхода нет или его пир поднят.
	Connected bool  `json:"connected"`
	Relayed   bool  `json:"relayed"`
	SinceUnix int64 `json:"sinceUnix"` // «в сети с» по нашим часам; 0 — не в сети
	RxBytes   int64 `json:"rxBytes"`
	TxBytes   int64 `json:"txBytes"`
	HomeMs    int64 `json:"homeMs"`    // -1 — не мерили или выхода нет (плитка скрыта)
	NeedsLink bool  `json:"needsLink"` // служба не зарегистрирована — нужна ссылка заново
	// Exit — выход, включённый в службе сейчас; "" — выхода нет или сети неизвестны.
	Exit string `json:"exit"`
	// NoExit — служба Connected, сети известны, выхода нет: «Без выхода — только сети».
	NoExit bool `json:"noExit"`
	// ExitDown — выход выбран, а его пир не поднялся за exitGrace: «Выход не отвечает».
	ExitDown bool `json:"exitDown"`
	// CanChangeExit — выходов больше одного: в подробностях ссылка «Сменить».
	CanChangeExit bool `json:"canChangeExit"`
	// DNS — исход проверки «DNS мимо JetBox» (core/dnscheck.Result): "bypass" — капсула
	// «DNS идёт мимо JetBox»; ok, old-box, no-answer, skipped (без выхода), "" — ничего не показываем.
	DNS string `json:"dns"`
}

// ExitCandidate — выход на экране «Выберите выход».
type ExitCandidate struct {
	ID     string `json:"id"`
	Active bool   `json:"active"` // ядро включило его сейчас
}

// Autostart — «Запускать JetBox при входе»: Supported — ОС умеет (Windows — HKCU Run, macOS — LaunchAgent
// из .pkg через launchctl enable/disable), иначе строка скрыта.
type Autostart struct {
	Supported bool `json:"supported"`
	Enabled   bool `json:"enabled"`
}

// State — всё, что рисует окно и трей. Ключа здесь нет — только маска.
type State struct {
	// Seq растёт с каждым изменением; окно отбрасывает состояние со Seq меньше уже показанного.
	Seq         uint64          `json:"seq"`
	Lang        string          `json:"lang"`
	Version     string          `json:"version"`
	Screen      Screen          `json:"screen"`
	Stage       string          `json:"stage"` // registering | connecting | choosing-exit
	BoxName     string          `json:"boxName"`
	LinkBoxName string          `json:"linkBoxName"`
	Host        string          `json:"host"`
	KeyMask     string          `json:"keyMask"`
	ExitName    string          `json:"exitName"`
	NoExit      bool            `json:"noExit"`      // в коробке запомнено «без выхода — только сети»
	AutoConnect bool            `json:"autoConnect"` // «Подключаться автоматически» (из коробки; нет коробки — false)
	Autostart   Autostart       `json:"autostart"`
	Candidates  []ExitCandidate `json:"candidates"`
	ErrorKind   string          `json:"errorKind"`
	ErrorOp     string          `json:"errorOp"` // Op* — на каком действии отказ
	ErrorDetail string          `json:"errorDetail"`
	CanRetry    bool            `json:"canRetry"` // только при ожидающей ссылке: повтор — это Connect
	OtherVPN    string          `json:"otherVpn"`
	Busy        bool            `json:"busy"`
	Panel       Panel           `json:"panel"`
	// LoginAvailable — вход по рабочей почте есть (Кабинет подключён).
	LoginAvailable bool       `json:"loginAvailable"`
	Login          LoginState `json:"login"`
	// HasAppToken — компьютер вошёл по почте: «Выйти» отзывает его в Кабинете, «Удалить
	// аккаунт» — в приложении; без токена — выход на компьютере и веб-страница удаления.
	HasAppToken bool `json:"hasAppToken"`
	// Support — адрес поддержки из 409 last_owner («Удалить аккаунт»).
	Support string `json:"support"`
	// Help — экран «Напишите нам» («Помощь» в трее и «Настройках»).
	Help HelpState `json:"help"`
}
