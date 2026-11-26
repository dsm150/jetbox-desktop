package flow

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/netbirdio/netbird/client/proto"

	"github.com/dsm150/jetbox-desktop/core/daemonclient"
	"github.com/dsm150/jetbox-desktop/core/exitpick"
	"github.com/dsm150/jetbox-desktop/core/jetboxlink"
	"github.com/dsm150/jetbox-desktop/core/jetboxlink/linktest"
)

const key = "0EF79C2F-1A34-4B21-9C0D-1BF529332998"

// fakeDaemon без своей блокировки — нарочно: гонку вызовов поймает -race,
// если Flow их не упорядочит.
type fakeDaemon struct {
	status        string
	statuses      []string // ответы Status по очереди (последний повторяется); пусто — status
	statusErr     error
	loginErr      error
	browser       bool
	upErr         error
	downErr       error
	logoutErr     error
	netsErr       error
	nets          []exitpick.Network
	deselectErr   error              // ответ DeselectExits
	afterDeselect []exitpick.Network // не nil — сети после DeselectExits
	mgmt          string             // ManagementState.URL в ответе Status (служба пишет его из профиля)
	calls         []string
	netsCalls     int
	loginKeys     []string                        // ключи, с которыми звали Login
	upHook        func(ctx context.Context) error // если задан — вместо upErr
	downCtx       []error                         // ctx.Err() на момент каждого Down
	ac            []bool                          // значения SetDisableAutoConnect по порядку
	acErr         error                           // ответ SetDisableAutoConnect
	traceAC       bool                            // писать SetDisableAutoConnect и в calls

	// Профили службы. Активный — active ("" — default), user — его пользователь.
	active, user string
	profiles     []string          // заведённые AddProfile и ещё не удалённые
	names        map[string]string // имя профиля по ID
	addErr       error             // ответ AddProfile
	addCreates   bool              // AddProfile с addErr всё же создал профиль (отмена после создания)
	activeErr    error             // ответ ActiveProfile
	listErr      error             // ответ ListProfiles
	listUsers    []string          // для кого звали ListProfiles
	removeErr    error             // ответ RemoveProfile (для существующего профиля)
	removeLocal  bool              // RemoveProfile с removeErr всё же удалил профиль (тайм-аут management)
	// strict — статусы как у службы: отказ Login → LoginFailed, вход и Down → Idle,
	// Up в LoginFailed — «up already in progress» (server.go:770-799, 1197), удачный Up → Connected.
	strict       bool
	switchErr    map[string]error                // ответ SwitchProfile по ID профиля
	configureErr error                           // ответ Configure
	loginHook    func(ctx context.Context) error // если задан — вместо loginErr
	configured   []string                        // в какие профили писал Configure/ConfigureProfile
	links        []string                        // daemonclient.LinkFrom у Configure*/Login* по порядку
}

func (f *fakeDaemon) Status(context.Context) (*proto.StatusResponse, error) {
	f.calls = append(f.calls, "Status")
	if f.statusErr != nil {
		return nil, f.statusErr
	}
	st := f.status
	if len(f.statuses) > 0 {
		st = f.statuses[0]
		if len(f.statuses) > 1 {
			f.statuses = f.statuses[1:]
		}
	}
	return &proto.StatusResponse{Status: st, FullStatus: &proto.FullStatus{
		ManagementState: &proto.ManagementState{URL: f.mgmt}}}, nil
}
func (f *fakeDaemon) Configure(ctx context.Context, mgmt, iface string, port int64) error {
	f.links = append(f.links, daemonclient.LinkFrom(ctx))
	f.calls = append(f.calls, "Configure "+mgmt+" "+iface)
	if f.configureErr == nil {
		f.configured = append(f.configured, f.activeID())
	}
	return f.configureErr
}
func (f *fakeDaemon) ConfigureProfile(ctx context.Context, id, _, mgmt, iface string, port int64) error {
	f.links = append(f.links, daemonclient.LinkFrom(ctx))
	f.calls = append(f.calls, "ConfigureProfile "+id+" "+mgmt+" "+iface)
	if f.configureErr == nil {
		f.configured = append(f.configured, id)
	}
	return f.configureErr
}

// LoginProfile — как служба: профиль становится активным до входа и остаётся им при отказе.
func (f *fakeDaemon) LoginProfile(ctx context.Context, id, user, k, mgmt string) (bool, error) {
	f.calls = append(f.calls, "LoginProfile "+id+" "+mgmt)
	f.active, f.user = id, user
	return f.doLogin(ctx, k)
}
func (f *fakeDaemon) Login(ctx context.Context, k, mgmt string) (bool, error) {
	f.calls = append(f.calls, "Login "+mgmt)
	return f.doLogin(ctx, k)
}
func (f *fakeDaemon) doLogin(ctx context.Context, k string) (bool, error) {
	f.links = append(f.links, daemonclient.LinkFrom(ctx))
	f.loginKeys = append(f.loginKeys, k)
	browser, err := f.browser, f.loginErr
	if f.loginHook != nil {
		browser, err = false, f.loginHook(ctx)
	}
	if f.strict {
		if err != nil {
			f.status = "LoginFailed"
		} else {
			f.status = "Idle"
		}
	}
	return browser, err
}
func (f *fakeDaemon) activeID() string {
	if f.active == "" {
		return "default"
	}
	return f.active
}

// ActiveProfile и ListProfiles — чтение, в calls не пишутся.
func (f *fakeDaemon) ActiveProfile(context.Context) (string, string, error) {
	if f.activeErr != nil {
		return "", "", f.activeErr
	}
	return f.activeID(), f.user, nil
}
func (f *fakeDaemon) ListProfiles(_ context.Context, user string) ([]daemonclient.Profile, error) {
	f.listUsers = append(f.listUsers, user)
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := []daemonclient.Profile{{ID: "default", Name: "default", Active: f.activeID() == "default"}}
	for _, id := range f.profiles {
		out = append(out, daemonclient.Profile{ID: id, Name: f.names[id], Active: f.activeID() == id})
	}
	return out, nil
}
func (f *fakeDaemon) AddProfile(_ context.Context, name string) (string, string, error) {
	f.calls = append(f.calls, "AddProfile")
	if f.addErr != nil && !f.addCreates {
		return "", "", f.addErr
	}
	if !strings.HasPrefix(name, "jetbox-") {
		return "", "", fmt.Errorf("имя профиля %q", name)
	}
	id := fmt.Sprintf("new%d", len(f.profiles)+1)
	f.profiles = append(f.profiles, id)
	if f.names == nil {
		f.names = map[string]string{}
	}
	f.names[id] = name
	if f.addErr != nil {
		return "", "", f.addErr
	}
	return id, f.user, nil
}
func (f *fakeDaemon) SwitchProfile(_ context.Context, id, user string) error {
	f.calls = append(f.calls, "SwitchProfile "+id)
	if err := f.switchErr[id]; err != nil {
		return err
	}
	f.active, f.user = id, user
	return nil
}
func (f *fakeDaemon) RemoveProfile(_ context.Context, id, _ string) error {
	f.calls = append(f.calls, "RemoveProfile "+id)
	if id == f.activeID() || id == "default" {
		return errors.New("нельзя удалить активный профиль или default")
	}
	for i, p := range f.profiles {
		if p == id {
			if f.removeErr != nil {
				if f.removeLocal {
					f.profiles = append(f.profiles[:i], f.profiles[i+1:]...)
				}
				return f.removeErr
			}
			f.profiles = append(f.profiles[:i], f.profiles[i+1:]...)
			return nil
		}
	}
	return status.Errorf(codes.NotFound, "profile %q not found", id)
}
func (f *fakeDaemon) Up(ctx context.Context) error {
	f.calls = append(f.calls, "Up")
	if f.strict && f.status == "LoginFailed" {
		return errors.New("up already in progress: current status LoginFailed")
	}
	err := f.upErr
	if f.upHook != nil {
		err = f.upHook(ctx)
	}
	if f.strict && err == nil {
		f.status = "Connected"
	}
	return err
}
func (f *fakeDaemon) Down(ctx context.Context) error {
	f.calls = append(f.calls, "Down")
	f.downCtx = append(f.downCtx, ctx.Err())
	if f.strict && f.downErr == nil {
		f.status = "Idle"
	}
	return f.downErr
}
func (f *fakeDaemon) Logout(context.Context) error {
	f.calls = append(f.calls, "Logout")
	return f.logoutErr
}
func (f *fakeDaemon) SetDisableAutoConnect(_ context.Context, disable bool) error {
	f.ac = append(f.ac, disable)
	if f.traceAC {
		f.calls = append(f.calls, fmt.Sprintf("DisableAutoConnect %v", disable))
	}
	return f.acErr
}
func (f *fakeDaemon) Networks(context.Context) ([]exitpick.Network, error) {
	f.netsCalls++
	if f.netsErr != nil {
		return nil, f.netsErr
	}
	return f.nets, nil
}
func (f *fakeDaemon) SelectExit(_ context.Context, id string) error {
	f.calls = append(f.calls, "SelectExit "+id)
	return nil
}
func (f *fakeDaemon) DeselectExits(_ context.Context, ids []string) error {
	f.calls = append(f.calls, "DeselectExits "+strings.Join(ids, ","))
	if f.afterDeselect != nil {
		f.nets = f.afterDeselect
	}
	return f.deselectErr
}

var demoNets = []exitpick.Network{{ID: "sv-demo-exit", Range: "0.0.0.0/0, ::/0"}}

func link(t *testing.T, raw string) jetboxlink.Payload {
	t.Helper()
	p, out := jetboxlink.ParseTrusted(raw) // правила формата; подпись — TestSignedLinkGoesToDaemon
	if out != jetboxlink.OK {
		t.Fatal(raw)
	}
	return p
}

// JetBox safety: фрагмент подписанной ссылки идёт в службу с Configure и Login (метаданные
// jetbox-link ставит daemonclient); ссылка без подписи — без него.
func TestSignedLinkGoesToDaemon(t *testing.T) {
	raw := linktest.Sign(demoLink)
	p, out := jetboxlink.ParseWith(raw, jetboxlink.ParseOptions{Keys: linktest.Keys()})
	if out != jetboxlink.OK || !p.Signed() {
		t.Fatal(out)
	}
	d := &fakeDaemon{status: "NeedsLogin", nets: demoNets}
	f, _ := newFlow(t, d)
	if _, err := f.Connect(context.Background(), p, Options{}, nil); err != nil {
		t.Fatal(err)
	}
	if len(d.links) != 2 || d.links[0] != p.Fragment || d.links[1] != p.Fragment {
		t.Fatalf("links %q", d.links)
	}
	// Замена подключения (новый профиль): ConfigureProfile и LoginProfile — тоже с ним.
	other := linktest.Sign("jetbox://connect#k=1EF79C2F-1A34-4B21-9C0D-1BF529332998&m=https%3A%2F%2Fmgmt.other.example&e=sv-x&n=X")
	q, _ := jetboxlink.ParseWith(other, jetboxlink.ParseOptions{Keys: linktest.Keys()})
	d.links = nil
	if _, err := f.Connect(context.Background(), q, Options{ConfirmSwitch: true}, nil); err != nil {
		t.Fatal(err, d.calls)
	}
	if len(d.links) != 2 || d.links[0] != q.Fragment || d.links[1] != q.Fragment {
		t.Fatalf("links замены %q, calls %v", d.links, d.calls)
	}
	// Без подписи — пусто.
	d2 := &fakeDaemon{status: "NeedsLogin", nets: demoNets}
	f2, _ := newFlow(t, d2)
	if _, err := f2.Connect(context.Background(), link(t, demoLink), Options{}, nil); err != nil {
		t.Fatal(err)
	}
	if len(d2.links) != 2 || d2.links[0] != "" || d2.links[1] != "" {
		t.Fatalf("links без подписи %q", d2.links)
	}
}

func newFlow(t *testing.T, d *fakeDaemon) (*Flow, *Store) {
	t.Helper()
	s := NewStore(filepath.Join(t.TempDir(), "box.json"))
	return New(d, s, Config{Iface: "JetBox", Port: 51830, ExitWait: 50 * time.Millisecond, ExitPoll: time.Millisecond,
		CurrentUser: func() (string, error) { return "ivan", nil }}), s
}

const demoLink = "jetbox://connect/#k=" + key + "&m=https%3A%2F%2Fnetbird.jet-net.net&e=sv-demo-exit&n=Demo"

func TestNewBoxHappyPath(t *testing.T) {
	d := &fakeDaemon{status: "NeedsLogin", nets: demoNets}
	f, s := newFlow(t, d)
	var stages []Stage
	res, err := f.Connect(context.Background(), link(t, demoLink), Options{}, func(st Stage) { stages = append(stages, st) })
	if err != nil || res.ExitID != "sv-demo-exit" || res.NeedsChoice {
		t.Fatal(res, err)
	}
	wantCalls := []string{"Status", "Configure https://netbird.jet-net.net JetBox", "Login https://netbird.jet-net.net", "Up", "SelectExit sv-demo-exit"}
	if !reflect.DeepEqual(d.calls, wantCalls) {
		t.Fatalf("calls %v", d.calls)
	}
	if !reflect.DeepEqual(stages, []Stage{StageRegistering, StageConnecting, StageChoosingExit, StageProtected}) {
		t.Fatalf("stages %v", stages)
	}
	b, ok, _ := s.Load()
	if !ok || b.Identity != "netbird.jet-net.net|sv-demo-exit|Demo" || b.Name != "Demo" || b.ExitNode != "sv-demo-exit" {
		t.Fatalf("box %+v", b)
	}
}

func TestSameBoxRegisteredStillLogsIn(t *testing.T) {
	// служба Idle, но пир мог быть удалён на management: Login без ключа не тратит
	// ключ, если пир жив, и перерегистрирует, если нет. Configure не нужен.
	d := &fakeDaemon{status: "Idle", nets: demoNets}
	f, s := newFlow(t, d)
	regAt := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	_ = s.Save(Box{Identity: "netbird.jet-net.net|sv-demo-exit", Name: "Старое имя", RegisteredAt: regAt})
	var stages []Stage
	if _, err := f.Connect(context.Background(), link(t, demoLink), Options{}, func(st Stage) { stages = append(stages, st) }); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.calls, []string{"Status", "Login https://netbird.jet-net.net", "Up", "SelectExit sv-demo-exit"}) {
		t.Fatalf("calls %v", d.calls)
	}
	if !reflect.DeepEqual(stages, []Stage{StageConnecting, StageChoosingExit, StageProtected}) {
		t.Fatalf("stages %v", stages)
	}
	b, _, _ := s.Load()
	if b.Name != "Demo" || !b.RegisteredAt.Equal(regAt) {
		t.Fatalf("box %+v", b)
	}
}

func TestSameBoxLoginRejected(t *testing.T) {
	d := &fakeDaemon{status: "Idle", nets: demoNets,
		loginErr: status.Error(codes.PermissionDenied, "couldn't add peer: setup key is invalid")}
	f, s := newFlow(t, d)
	_ = s.Save(Box{Identity: "netbird.jet-net.net|sv-demo-exit"})
	_, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	if KindOf(err) != KindLinkExpired {
		t.Fatal(err)
	}
}

func TestSameBoxButNeedsLoginRegistersAgain(t *testing.T) {
	d := &fakeDaemon{status: "NeedsLogin", nets: demoNets}
	f, s := newFlow(t, d)
	_ = s.Save(Box{Identity: "netbird.jet-net.net|sv-demo-exit"})
	var stages []Stage
	if _, err := f.Connect(context.Background(), link(t, demoLink), Options{}, func(st Stage) { stages = append(stages, st) }); err != nil {
		t.Fatal(err)
	}
	want := []string{"Status", "Configure https://netbird.jet-net.net JetBox", "Login https://netbird.jet-net.net", "Up", "SelectExit sv-demo-exit"}
	if !reflect.DeepEqual(d.calls, want) {
		t.Fatalf("calls %v", d.calls)
	}
	if stages[0] != StageRegistering {
		t.Fatalf("stages %v", stages)
	}
	if b, _, _ := s.Load(); b.RegisteredAt.IsZero() {
		t.Fatal("RegisteredAt не обновлён после новой регистрации")
	}
}

func TestEmptyStoreButDaemonRegisteredIsForeign(t *testing.T) {
	// тот же management, но выхода из ссылки в сетях службы нет — регистрация чужая
	otherNets := []exitpick.Network{{ID: "other-exit", Range: "0.0.0.0/0"}}
	d := &fakeDaemon{status: "Connected", nets: otherNets, mgmt: "https://netbird.jet-net.net:443"}
	f, s := newFlow(t, d)
	_, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	var fe *Error
	if !errors.As(err, &fe) || fe.Kind != KindOtherBox || fe.Detail != "" {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.calls, []string{"Status"}) {
		t.Fatalf("служба тронута без подтверждения: %v", d.calls)
	}
	if _, ok, _ := s.Load(); ok {
		t.Fatal("коробка записана без подтверждения")
	}

	d.calls = nil
	if _, err := f.Connect(context.Background(), link(t, demoLink), Options{ConfirmSwitch: true}, nil); err != nil {
		t.Fatal(err)
	}
	want := append([]string{"Status", "Down", "AddProfile", "ConfigureProfile new1 https://netbird.jet-net.net JetBox", "LoginProfile new1 https://netbird.jet-net.net", "SwitchProfile new1", "Up"}, "SelectExit other-exit")
	if !reflect.DeepEqual(d.calls, want) {
		t.Fatalf("calls %v", d.calls)
	}
}

func TestSwitchToOtherManagementUsesNewProfile(t *testing.T) {
	d := &fakeDaemon{status: "Connected", nets: demoNets}
	f, s := newFlow(t, d)
	_ = s.Save(Box{Identity: "old.example.com|x", ManagementURL: "https://old.example.com"})
	if _, err := f.Connect(context.Background(), link(t, demoLink), Options{ConfirmSwitch: true}, nil); err != nil {
		t.Fatal(err)
	}
	want := append([]string{"Status", "Down", "AddProfile", "ConfigureProfile new1 https://netbird.jet-net.net JetBox", "LoginProfile new1 https://netbird.jet-net.net", "SwitchProfile new1", "Up"}, "SelectExit sv-demo-exit")
	if !reflect.DeepEqual(d.calls, want) {
		t.Fatalf("calls %v", d.calls)
	}
	if b, _, _ := s.Load(); b.Identity != "netbird.jet-net.net|sv-demo-exit|Demo" || b.ProfileID != "new1" {
		t.Fatalf("box %+v", b)
	}
}

func TestBoxSavedAfterLoginEvenIfUpFails(t *testing.T) {
	d := &fakeDaemon{statuses: []string{"NeedsLogin", "Idle"}, upErr: status.Error(codes.Unavailable, "connection refused")}
	f, s := newFlow(t, d)
	_, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	if KindOf(err) != KindServerUnreachable {
		t.Fatal(err)
	}
	b, ok, _ := s.Load()
	if !ok || b.Identity != "netbird.jet-net.net|sv-demo-exit|Demo" || b.RegisteredAt.IsZero() {
		t.Fatalf("коробка не запомнена после регистрации: %+v %v", b, ok)
	}
}

func TestUpErrorThenNeedsLoginIsLinkExpired(t *testing.T) {
	d := &fakeDaemon{statuses: []string{"NeedsLogin", "NeedsLogin"}, upErr: errors.New("up failed")}
	f, _ := newFlow(t, d)
	_, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	if KindOf(err) != KindLinkExpired {
		t.Fatal(err)
	}
}

func TestServerUnreachableButOfflineIsNoInternet(t *testing.T) {
	deadline := status.Error(codes.DeadlineExceeded, "context deadline exceeded")
	for _, online := range []bool{false, true} {
		want := KindServerUnreachable
		if !online {
			want = KindNoInternet
		}
		on := online
		// Login
		d := &fakeDaemon{status: "NeedsLogin", loginErr: deadline}
		f, _ := newFlow(t, d)
		f.cfg.Online = func(context.Context) bool { return on }
		if _, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil); KindOf(err) != want {
			t.Fatalf("login online=%v: %v", online, err)
		}
		// Up
		d = &fakeDaemon{statuses: []string{"NeedsLogin", "Idle"}, upErr: deadline}
		f, _ = newFlow(t, d)
		f.cfg.Online = func(context.Context) bool { return on }
		if _, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil); KindOf(err) != want {
			t.Fatalf("up online=%v: %v", online, err)
		}
	}
}

func TestNetworksAlwaysFailingIsError(t *testing.T) {
	d := &fakeDaemon{status: "NeedsLogin", netsErr: status.Error(codes.Internal, "no engine")}
	f, _ := newFlow(t, d)
	res, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	var fe *Error
	if !errors.As(err, &fe) || fe.Kind != KindUnknown || fe.Detail != "список сетей" || res.NeedsChoice {
		t.Fatal(res, err)
	}
	if d.netsCalls < 2 {
		t.Fatalf("Networks спрошен %d раз", d.netsCalls)
	}
}

func TestPickedExitStored(t *testing.T) {
	d := &fakeDaemon{status: "NeedsLogin", nets: []exitpick.Network{{ID: "real-exit", Range: "0.0.0.0/0"}}}
	f, s := newFlow(t, d)
	res, err := f.Connect(context.Background(), link(t, "jetbox://connect#k="+key+"&e=typo"), Options{}, nil)
	if err != nil || res.ExitID != "real-exit" {
		t.Fatal(res, err)
	}
	if b, _, _ := s.Load(); b.ExitNode != "real-exit" {
		t.Fatalf("box %+v", b)
	}
}

func TestOtherBoxNeedsConfirmation(t *testing.T) {
	d := &fakeDaemon{status: "Connected", nets: demoNets}
	f, s := newFlow(t, d)
	_ = s.Save(Box{Identity: "netbird.jet-net.net|other-exit"})
	_, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	if KindOf(err) != KindOtherBox {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.calls, []string{"Status"}) {
		t.Fatalf("служба тронута без подтверждения: %v", d.calls)
	}
}

func TestOtherBoxConfirmedUsesNewProfile(t *testing.T) {
	d := &fakeDaemon{status: "Connected", nets: demoNets}
	f, s := newFlow(t, d)
	_ = s.Save(Box{Identity: "netbird.jet-net.net|other-exit"})
	if _, err := f.Connect(context.Background(), link(t, demoLink), Options{ConfirmSwitch: true}, nil); err != nil {
		t.Fatal(err)
	}
	want := append([]string{"Status", "Down", "AddProfile", "ConfigureProfile new1 https://netbird.jet-net.net JetBox", "LoginProfile new1 https://netbird.jet-net.net", "SwitchProfile new1", "Up"}, "SelectExit sv-demo-exit")
	if !reflect.DeepEqual(d.calls, want) {
		t.Fatalf("calls %v", d.calls)
	}
}

func TestServiceMissing(t *testing.T) {
	d := &fakeDaemon{statusErr: status.Error(codes.Unavailable, "pipe not found")}
	f, _ := newFlow(t, d)
	_, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	if KindOf(err) != KindServiceMissing {
		t.Fatal(err)
	}
}

func TestExpiredKeyNotRemembered(t *testing.T) {
	d := &fakeDaemon{status: "NeedsLogin", loginErr: status.Error(codes.PermissionDenied, "invalid setup key")}
	f, s := newFlow(t, d)
	_, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	if KindOf(err) != KindLinkExpired {
		t.Fatal(err)
	}
	if _, ok, _ := s.Load(); ok {
		t.Fatal("коробка запомнена после отказа")
	}
}

func TestBrowserLoginRefused(t *testing.T) {
	d := &fakeDaemon{status: "NeedsLogin", browser: true}
	f, _ := newFlow(t, d)
	_, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	if KindOf(err) != KindNeedsBrowserLogin {
		t.Fatal(err)
	}
}

func TestManyExitsNeedChoice(t *testing.T) {
	d := &fakeDaemon{status: "NeedsLogin", nets: []exitpick.Network{
		{ID: "a-exit", Range: "0.0.0.0/0"}, {ID: "b-exit", Range: "0.0.0.0/0"}}}
	f, s := newFlow(t, d)
	res, err := f.Connect(context.Background(), link(t, "jetbox://connect#k="+key+"&e=typo"), Options{}, nil)
	if err != nil || !res.NeedsChoice || !reflect.DeepEqual(res.Candidates, []exitpick.Candidate{{ID: "a-exit"}, {ID: "b-exit"}}) {
		t.Fatal(res, err)
	}
	if err := f.ChooseExit(context.Background(), "b-exit"); err != nil {
		t.Fatal(err)
	}
	if d.calls[len(d.calls)-1] != "SelectExit b-exit" {
		t.Fatal(d.calls)
	}
	if b, _, _ := s.Load(); b.ExitNode != "b-exit" {
		t.Fatalf("выбор не запомнен: %+v", b)
	}
}

func TestNoExitsYetStillConnected(t *testing.T) {
	d := &fakeDaemon{status: "NeedsLogin"}
	f, _ := newFlow(t, d)
	res, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	if err != nil || !res.NeedsChoice || len(res.Candidates) != 0 {
		t.Fatal(res, err)
	}
}

func TestOtherVPNStopsUnlessIgnored(t *testing.T) {
	d := &fakeDaemon{status: "NeedsLogin", nets: demoNets}
	f, _ := newFlow(t, d)
	f.cfg.OtherVPN = func(context.Context) (string, bool) { return "NetBird", true }
	_, err := f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
	var fe *Error
	if !errors.As(err, &fe) || fe.Kind != KindOtherVPN || fe.Detail != "NetBird" {
		t.Fatal(err)
	}
	if _, err := f.Connect(context.Background(), link(t, demoLink), Options{IgnoreOtherVPN: true}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestForgetLogsOutAndClears(t *testing.T) {
	d := &fakeDaemon{status: "Connected"}
	f, s := newFlow(t, d)
	_ = s.Save(Box{Identity: "x|y"})
	if err := f.Forget(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Load(); ok || d.calls[len(d.calls)-1] != "Logout" {
		t.Fatal(d.calls)
	}
}

func TestForgetLogoutFailsStillForgets(t *testing.T) {
	d := &fakeDaemon{status: "Connected", logoutErr: status.Error(codes.DeadlineExceeded, "context deadline exceeded")}
	f, s := newFlow(t, d)
	_ = s.Save(Box{Identity: "x|y"})
	err := f.Forget(context.Background())
	if KindOf(err) != KindServerUnreachable {
		t.Fatal(err)
	}
	if _, ok, _ := s.Load(); ok {
		t.Fatal("коробка не забыта")
	}
}

func TestForgetLogoutPrivilegeErrorIsUnknown(t *testing.T) {
	d := &fakeDaemon{logoutErr: status.Error(codes.PermissionDenied, "not allowed")}
	f, _ := newFlow(t, d)
	if err := f.Forget(context.Background()); KindOf(err) != KindUnknown {
		t.Fatal(err)
	}
}

func TestReconnectNeedsLink(t *testing.T) {
	d := &fakeDaemon{status: "NeedsLogin"}
	f, s := newFlow(t, d)
	_ = s.Save(Box{Identity: "x|y"})
	if err := f.Reconnect(context.Background()); KindOf(err) != KindNeedsLink {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d.calls, []string{"Status"}) {
		t.Fatalf("calls %v", d.calls)
	}
}

func TestReconnectUpErrorClassified(t *testing.T) {
	d := &fakeDaemon{status: "Idle", upErr: status.Error(codes.DeadlineExceeded, "context deadline exceeded")}
	f, _ := newFlow(t, d)
	f.cfg.Online = func(context.Context) bool { return false }
	err := f.Reconnect(context.Background())
	var fe *Error
	if !errors.As(err, &fe) || fe.Kind != KindNoInternet {
		t.Fatal(err)
	}
	if err := f.Reconnect(context.Background()); err == nil {
		t.Fatal("ожидалась ошибка")
	}
	d.upErr = nil
	if err := f.Reconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestDisconnectErrorWrapped(t *testing.T) {
	d := &fakeDaemon{downErr: errors.New("boom")}
	f, _ := newFlow(t, d)
	var fe *Error
	if err := f.Disconnect(context.Background()); !errors.As(err, &fe) {
		t.Fatal(err)
	}
}

func TestConcurrentConnectDisconnectNoRace(t *testing.T) {
	d := &fakeDaemon{status: "NeedsLogin", nets: demoNets}
	f, _ := newFlow(t, d)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = f.Connect(context.Background(), link(t, demoLink), Options{}, nil)
		}()
		go func() {
			defer wg.Done()
			_ = f.Disconnect(context.Background())
			_ = f.Reconnect(context.Background())
			_ = f.ChooseExit(context.Background(), "sv-demo-exit")
		}()
	}
	wg.Wait()
}

var _ Daemon = (*daemonclient.Client)(nil)

// Завершающая точка хоста management не делает адрес другим (находка Android).
func TestSameManagementTrailingDot(t *testing.T) {
	if !sameManagement("https://netbird.jet-net.net.:443", "https://NetBird.jet-net.net") {
		t.Fatal(normManagement("https://netbird.jet-net.net.:443"))
	}
	if sameManagement("https://netbird.jet-net.net", "https://netbird.jet-net.net.evil") {
		t.Fatal("чужой хост совпал")
	}
}
