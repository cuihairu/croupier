package otp

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

// rfc6238Secret is the ASCII seed used by RFC 6238 Appendix B,
// "12345678901234567890", base32-encoded (no padding) as the constant below.
var rfc6238Secret = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(
	[]byte("12345678901234567890"),
)

// referenceTOTP is a TOTP computation **independent of this package's implementation**, used only
// for cross-checking. It is written directly from the pseudocode in RFC 6238 Appendix B and does
// not reuse hotp/DecodeSecret, avoiding the tautology of verifying the code under test with itself.
func referenceTOTP(secret []byte, unixSeconds int64, digits int) string {
	counter := uint64(unixSeconds / 30)
	msg := make([]byte, 8)
	binary.BigEndian.PutUint64(msg, counter)
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg)
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := int64(sum[offset]&0x7f)<<24 |
		int64(sum[offset+1])<<16 |
		int64(sum[offset+2])<<8 |
		int64(sum[offset+3])
	mod := int64(1)
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, value%mod)
}

// TestRFC6238AppendixB_ReferenceVectors locks the implementation to RFC 6238 Appendix B.
//
// This is the fundamental basis for trusting it without pulling in pquerna/otp: the handwritten
// implementation aligns entry by entry with the spec's **official test vectors** (SHA-1, 8 digits).
//
// The reference implementation also needs 8-digit output while this package's Digits constant is 6 (login),
// so the 8-digit vectors are verified via hotp with an explicit count, and 6-digit truncation separately.
func TestRFC6238AppendixB_ReferenceVectors(t *testing.T) {
	t.Parallel()

	// RFC 6238 Appendix B, Table 1 (SHA1)
	vectors := []struct {
		unix int64
		want string // 8-digit TOTP
	}{
		{59, "94287082"},
		{1111111109, "07081804"},
		{1111111111, "14050471"},
		{1234567890, "89005924"},
		{2000000000, "69279037"},
		{20000000000, "65353130"},
	}

	key, ok := DecodeSecret(rfc6238Secret)
	if !ok {
		t.Fatalf("RFC 种子 base32 解码失败: %s", rfc6238Secret)
	}
	// The seed must be "12345678901234567890", otherwise the vectors themselves don't line up
	if string(key) != "12345678901234567890" {
		t.Fatalf("种子解码为 %q, 期望 12345678901234567890", string(key))
	}

	for _, v := range vectors {
		v := v
		t.Run(strconv.FormatInt(v.unix, 10), func(t *testing.T) {
			t.Parallel()
			got := hotp(key, uint64(v.unix/30), 8)
			if got != v.want {
				t.Fatalf("hotp(t=%d) = %q, RFC 6238 期望 %q", v.unix, got, v.want)
			}
			// The independent reference implementation must produce the same result
			if ref := referenceTOTP(key, v.unix, 8); ref != v.want {
				t.Fatalf("参考实现 = %q, 与 RFC 向量 %q 不符（向量或参考实现有误）", ref, v.want)
			}
		})
	}
}

// Login uses 6 digits. RFC 6238 "truncation" takes the dynamically truncated 31-bit integer
// modulo 10^digits; it is **not** the first 6 characters of the 8-digit string - the two differ
// (e.g. value=7081804 -> 8-digit "07081804", 6-digit "081804"). So this test aligns with the
// independent reference implementation at 6 digits, not string-comparing against the 8-digit form.
func TestRFC6238_SixDigitsMatchIndependentReference(t *testing.T) {
	t.Parallel()
	key, _ := DecodeSecret(rfc6238Secret)
	for _, unix := range []int64{59, 1111111109, 1234567890, 2000000000, 20000000000} {
		got := hotp(key, uint64(unix/30), Digits)
		if ref := referenceTOTP(key, unix, Digits); got != ref {
			t.Fatalf("t=%d: 6 位 = %q, 独立参考实现 = %q", unix, got, ref)
		}
	}
	// Explicitly lock down an easy mistake: 6 digits are not the string prefix of the 8 digits.
	if eight, six := hotp(key, uint64(1111111109/30), 8), hotp(key, uint64(1111111109/30), Digits); six == eight[:6] {
		t.Fatalf("6 位(%q) 不应等于 8 位(%q) 的字符串前缀——RFC 6238 是对 31 位值取模", six, eight)
	}
	if got := hotp(key, uint64(1111111109/30), Digits); got != "081804" {
		t.Fatalf("t=1111111109 6 位 = %q, 期望 081804", got)
	}
}

func TestCodeAt_MatchesRFCVectors(t *testing.T) {
	t.Parallel()
	for _, v := range []struct {
		unix int64
		want string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1234567890, "005924"},
		{20000000000, "353130"},
	} {
		got, ok := CodeAt(rfc6238Secret, time.Unix(v.unix, 0))
		if !ok {
			t.Fatalf("CodeAt(t=%d) 解码失败", v.unix)
		}
		if got != v.want {
			t.Fatalf("CodeAt(t=%d) = %q, 期望 %q", v.unix, got, v.want)
		}
	}
}

func TestVerifyTOTPAt_AcceptsRFCVectorCode(t *testing.T) {
	t.Parallel()
	at := time.Unix(1111111109, 0)
	if !VerifyTOTPAt(rfc6238Secret, "081804", 0, at) {
		t.Fatal("应接受该时刻的验证码")
	}
	if VerifyTOTPAt(rfc6238Secret, "081805", 0, at) {
		t.Fatal("不应接受错误验证码")
	}
}

// With skew=1 the code of the previous/next time step is accepted; with skew=0 it is not.
func TestVerifyTOTPAt_SkewWindow(t *testing.T) {
	t.Parallel()
	base := time.Unix(1_700_000_000, 0)
	prev := codeAt(t, rfc6238Secret, base.Add(-Period*time.Second))
	next := codeAt(t, rfc6238Secret, base.Add(Period*time.Second))

	if VerifyTOTPAt(rfc6238Secret, prev, 0, base) {
		t.Fatal("skew=0 不应接受上一时间步的码")
	}
	if !VerifyTOTPAt(rfc6238Secret, prev, 1, base) {
		t.Fatal("skew=1 应接受上一时间步的码")
	}
	if !VerifyTOTPAt(rfc6238Secret, next, 1, base) {
		t.Fatal("skew=1 应接受下一时间步的码")
	}
	if VerifyTOTPAt(rfc6238Secret, next, 0, base) {
		t.Fatal("skew=0 不应接受下一时间步的码")
	}
}

// VerifyTOTP (no explicit time) must still go through time.Now - locks in that the refactor did not change production behavior.
func TestVerifyTOTP_UsesCurrentTime(t *testing.T) {
	secret, err := GenerateSecret()
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	now, ok := CodeAt(secret, time.Now())
	if !ok {
		t.Fatal("CodeAt 失败")
	}
	if !VerifyTOTP(secret, now, 1) {
		t.Fatalf("VerifyTOTP 应接受当前时刻的验证码 %q", now)
	}
}

func TestDecodeSecret_AcceptsExporterFormats(t *testing.T) {
	t.Parallel()
	want := "12345678901234567890"
	// The space-grouped form is derived from the real base32 to avoid a mistyped handwritten constant (which is exactly why this test failed originally)
	var spaced string
	for i, c := range rfc6238Secret {
		if i > 0 && i%4 == 0 {
			spaced += " "
		}
		spaced += string(c)
	}
	cases := map[string]string{
		"标准无补位":    rfc6238Secret,
		"小写":       strings.ToLower(rfc6238Secret),
		"带补位":      base32.StdEncoding.EncodeToString([]byte(want)),
		"空格分组":     spaced,
		"小写+空格":    strings.ToLower(spaced),
		"大小写混合加空格": mixCase(spaced),
		"前后空白":     "  " + rfc6238Secret + "\n",
	}
	for name, in := range cases {
		in := in
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, ok := DecodeSecret(in)
			if !ok {
				t.Fatalf("DecodeSecret(%q) 应成功", in)
			}
			if string(got) != want {
				t.Fatalf("解码为 %q, 期望 %q", string(got), want)
			}
		})
	}
}

// mixCase alternates letter case, covering the mixed-case import form.
func mixCase(s string) string {
	out := []rune(s)
	for i, r := range out {
		if r >= 'A' && r <= 'Z' {
			if i%2 == 0 {
				out[i] = r + 32
			}
		} else if r >= 'a' && r <= 'z' && i%2 == 1 {
			out[i] = r - 32
		}
	}
	return string(out)
}

func TestDecodeSecret_RejectsGarbage(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"", "   ", "=", "not-base32!!", "1"} {
		if _, ok := DecodeSecret(in); ok {
			t.Fatalf("DecodeSecret(%q) 应失败", in)
		}
	}
}

func TestCodeAt_InvalidSecret(t *testing.T) {
	t.Parallel()
	if _, ok := CodeAt("!!!", time.Now()); ok {
		t.Fatal("非法密钥应返回 ok=false")
	}
}

func codeAt(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	c, ok := CodeAt(secret, at)
	if !ok {
		t.Fatalf("CodeAt 失败")
	}
	return c
}
