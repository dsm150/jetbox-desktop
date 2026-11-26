package daemonclient

import (
	"context"
	"strings"

	"google.golang.org/grpc/metadata"
)

// LinkMetadataKey — ключ исходящих метаданных gRPC с подписанной ссылкой подключения
// (JetBox safety; патч службы 0009): служба сама проверяет подпись фрагмента, что `m` из
// подписанных параметров — management запроса, а `k` — его setup key.
const LinkMetadataKey = "jetbox-link"

type linkKey struct{}

// WithLink кладёт в контекст фрагмент подписанной ссылки (всё после `#`, как пришёл, с `s`).
// Configure, ConfigureProfile (SetConfig с management), Login и LoginProfile отправят его
// службе метаданными LinkMetadataKey; прочие вызовы — нет. Пустой фрагмент (ссылки без
// подписи, Reconnect) — контекст как есть, метаданных нет. Фрагмент — секрет (setup key):
// живёт только в контексте вызова, в журнал не пишется.
func WithLink(ctx context.Context, fragment string) context.Context {
	if fragment == "" {
		return ctx
	}
	return context.WithValue(ctx, linkKey{}, fragment)
}

// LinkFrom — фрагмент из контекста (WithLink); пусто — его нет.
func LinkFrom(ctx context.Context) string {
	s, _ := ctx.Value(linkKey{}).(string)
	return s
}

// linkContext — исходящие метаданные со ссылкой для вызова, которому служба проверяет
// подпись (SetConfig с management, Login).
func linkContext(ctx context.Context) context.Context {
	if frag := LinkFrom(ctx); frag != "" {
		return metadata.AppendToOutgoingContext(ctx, LinkMetadataKey, asciiFragment(frag))
	}
	return ctx
}

// asciiFragment — grpc-go не пропускает в метаданных байты вне 0x20–0x7E (Internal: «non-printable
// ASCII»): ссылка с сырым UTF-8 (n=Кафе) уронила бы SetConfig и Login. Такие байты — `%XX`; `%`
// не трогаем (он уже экранирован). Служба раскодирует значения при разборе — подпись сойдётся.
func asciiFragment(frag string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(frag); i++ {
		c := frag[i]
		if c >= 0x20 && c <= 0x7e {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0x0f])
	}
	return b.String()
}
