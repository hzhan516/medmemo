package port

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/url"

	"github.com/hzhan516/medmemo/pkg/models"
)

// ErrNotCleared 表示内容未经出站校验，适配器拒绝发往非本机地址。
var ErrNotCleared = errors.New("出站内容未通过校验，已拒绝发送")

// Clearance 是出站校验结果的凭证：只放行同一目的地址上的同一份内容。
type Clearance struct {
	endpoint      string
	digest        [sha256.Size]byte
	singleAttempt bool
	recheck       func(context.Context) error
}

// NewClearance 为已校验的消息签发凭证。singleAttempt 用于一次性授权，禁止自动重试；
// recheck 在每次发送前执行，用于发现授权后的配置变化。
func NewClearance(endpoint string, messages []models.Message, singleAttempt bool, recheck func(context.Context) error) Clearance {
	return Clearance{endpoint: endpoint, digest: ContentDigest(messages), singleAttempt: singleAttempt, recheck: recheck}
}

// ContentDigest 计算消息序列的摘要，角色与边界参与计算。
func ContentDigest(messages []models.Message) [sha256.Size]byte {
	hash := sha256.New()
	for _, m := range messages {
		_, _ = fmt.Fprintf(hash, "%d:%s%d:%s", len(m.Role), m.Role, len(m.Content), m.Content)
	}
	var sum [sha256.Size]byte
	copy(sum[:], hash.Sum(nil))
	return sum
}

type clearanceKey struct{}

// WithClearance 将凭证附到请求上下文。
func WithClearance(ctx context.Context, c Clearance) context.Context {
	return context.WithValue(ctx, clearanceKey{}, c)
}

// VerifyClearance 由适配器在每次实际发送前调用。只有没带凭证的回环请求直接放行；
// 回环上也可能是转发代理或云端模型，所以带了凭证就照常核对。
func VerifyClearance(ctx context.Context, endpoint string, messages []models.Message, attempt int) error {
	c, ok := ctx.Value(clearanceKey{}).(Clearance)
	if !ok {
		if IsLoopbackEndpoint(endpoint) {
			return nil
		}
		return ErrNotCleared
	}
	if c.endpoint != endpoint || c.digest != ContentDigest(messages) {
		return ErrNotCleared
	}
	if c.singleAttempt && attempt > 0 {
		return fmt.Errorf("一次性授权不允许重试: %w", ErrNotCleared)
	}
	if c.recheck != nil {
		if err := c.recheck(ctx); err != nil {
			return fmt.Errorf("outbound recheck failed: %w", err)
		}
	}
	return nil
}

// IsLoopbackEndpoint 只认字面量回环地址和 localhost；主机名子串不能证明本地性。
func IsLoopbackEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Hostname() == "localhost" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}
