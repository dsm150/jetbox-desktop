package support

import (
	"strings"
	"testing"
)

// Только выдуманные значения.
const (
	setupKey = "3F2504E0-4F89-41D3-9A0C-0305E82C3301"         // gitleaks:allow — выдуманное значение
	wgKey    = "yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=" // gitleaks:allow — выдуманное значение
	sig      = "q8Zk3vY2bW1nT0xR5pLs9uJd4hGf7eCa2Bn6Mk1Qw3Er5Ty7Ui9Op0As2Df4Gh6Jk8Lz1Xc3Vb5Nm7Qw9Er1Ty3Ui5Op7"
	token    = "jbd_9f8e7d6c5b4a39281706f5e4d3c2b1a0ZZtest" // gitleaks:allow — выдуманное значение
	mgmt     = "acme-mgmt.example.net"
)

func TestFilterSecrets(t *testing.T) {
	lines := []string{
		"link jetbox://connect#k=" + setupKey + "&m=https%3A%2F%2F" + mgmt + "&s=" + sig,
		"open https://other.example/x/connect?a=1#m=x&K=" + setupKey + "&s=" + sig + " done",
		`<link ok key=••••••••…3301 signed=true len=170>`,
		"peer key " + wgKey + " connected",
		"Authorization: Bearer " + token,
		"token=" + token + " saved",
		"login as ivan.petrov@acme.example ok",
		"management https://" + strings.ToUpper(mgmt) + ":443 connected",
		"setup key " + setupKey + " registered",
		"sig s=" + sig,
		`detail="rpc error: dial tcp: lookup netbird.old-client.ru on 192.168.1.1:53: no such host"`,
		"https://box.jet-net.net/c?k=x&m=netbird.x.ru",
		"saved jbd_AbCdEfGhIjKlMnOpQrStUvWxYzAbCdEfGhIjKlMnOpQ",
	}
	for _, l := range lines {
		got := Filter(l, mgmt)
		for _, secret := range []string{setupKey, "3F2504E0", wgKey, sig[:20], token, "AbCdEfGh", "old-client", "netbird.x.ru", "ivan.petrov", "acme-mgmt", "ACME-MGMT", "3301"} {
			if strings.Contains(got, secret) {
				t.Errorf("Filter(%q) = %q: leaked %q", l, got, secret)
			}
		}
	}
}

func TestFilterKeepsUseful(t *testing.T) {
	cases := []struct{ in, want string }{
		{"2026/11/28 10:11:12.123456 state Connected relayed=false", "2026/11/28 10:11:12.123456 state Connected relayed=false"},
		{"home 100.64.0.1:53 rtt 12ms", "home 100.64.0.1:53 rtt 12ms"},
		{"lan 192.168.1.5 gw 10.0.0.1 lo 127.0.0.1 ::1", "lan 192.168.1.5 gw 10.0.0.1 lo 127.0.0.1 ::1"},
		{"relay 203.0.113.17:3478", "relay *.*.*.17:3478"},
		{"v6 2001:db8:85a3::8a2e:370:7334 ula fd00::1", "v6 <ipv6> ula fd00::1"},
		{"canary 192.0.2.53", "canary 192.0.2.53"},
		{"cabinet: Unauthorized (HTTP 401)", "cabinet: Unauthorized (HTTP 401)"},
		{"github.com/wailsapp/wails/v3/pkg/application.(*WebviewWindow)", "github.com/wailsapp/wails/v3/pkg/application.(*WebviewWindow)"},
		{"login ab@x.ru", "login a***@x.ru"},
		{"open app.log box.json flow.go", "open app.log box.json flow.go"},
		{"cabinet https://box.jet-net.net/api canary n1a2.dnscheck.jet-net.net", "cabinet https://box.jet-net.net/api canary n1a2.dnscheck.jet-net.net"},
		{"lookup netbird.example.org failed", "lookup <host> failed"},
	}
	for _, c := range cases {
		if got := Filter(c.in); got != c.want {
			t.Errorf("Filter(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestMaskEmail(t *testing.T) {
	for in, want := range map[string]string{
		"ivan@acme.ru": "iv***@acme.ru", "ab@x.ru": "a***@x.ru", "иван@почта.рф": "ив***@почта.рф",
		"bad": "", "@x.ru": "", "a@": "",
	} {
		if got := MaskEmail(in); got != want {
			t.Errorf("MaskEmail(%q) = %q, want %q", in, got, want)
		}
	}
}
