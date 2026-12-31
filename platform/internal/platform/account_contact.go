package platform

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var phonePattern = regexp.MustCompile(`^\+[1-9][0-9]{7,14}$`)

// contact is a normalized email or phone. column is one of two constants, never input.
type contact struct{ column, channel, value string }

func accountContact(value Object) (contact, error) {
	_, hasEmail := value["email"]
	_, hasPhone := value["phone"]
	if hasEmail == hasPhone {
		return contact{}, invalid("Укажите либо email, либо phone")
	}
	if hasEmail {
		email, err := accountEmail(str(value, "email"))
		return contact{"email", "email", email}, err
	}
	phone, err := accountPhone(str(value, "phone"))
	return contact{"phone", "sms", phone}, err
}

func accountPhone(value string) (string, error) {
	value = strings.TrimSpace(value)
	if !phonePattern.MatchString(value) {
		return "", invalidAt("/phone", "PHONE_FORMAT", "Укажите номер в формате E.164, например +79991234567")
	}
	return value, nil
}

func (a *App) contactTaken(ctx context.Context, c contact) (bool, error) {
	var taken bool
	err := a.DB.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE "+c.column+"=$1)", c.value).Scan(&taken)
	return taken, err
}

func (a *App) smsConfigured() bool { return a.sendAccountSMS != nil || a.Config.SMSURL != "" }

// smsBudget is checked before looking at the account, so an exhausted daily budget gives
// the same answer for known and unknown numbers.
func (a *App) smsBudget(ctx context.Context, reserve bool) error {
	limit := a.Config.SMSDailyLimit
	if limit < 1 {
		limit = 200
	}
	var ok bool
	var err error
	if reserve {
		err = a.DB.Pool.QueryRow(ctx, `WITH used AS (INSERT INTO sms_daily_usage(day,sent) VALUES(current_date,1)
			ON CONFLICT(day) DO UPDATE SET sent=sms_daily_usage.sent+1 WHERE sms_daily_usage.sent<$1 RETURNING sent) SELECT EXISTS(SELECT 1 FROM used)`, limit).Scan(&ok)
	} else {
		err = a.DB.Pool.QueryRow(ctx, "SELECT coalesce((SELECT sent FROM sms_daily_usage WHERE day=current_date),0)<$1", limit).Scan(&ok)
	}
	if err == nil && !ok {
		return fail(429, "SMS_BUDGET_EXCEEDED", "Дневной лимит SMS исчерпан. Используйте почту или повторите завтра")
	}
	return err
}

// sendSMS uses a small provider-neutral HTTPS adapter: POST {to,text,idempotency_key}.
func (a *App) sendSMS(ctx context.Context, id, phone, text string) error {
	if a.sendAccountSMS != nil {
		return a.sendAccountSMS(ctx, phone, text)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.Config.SMSURL, bytes.NewReader(encode(Object{"to": phone, "text": text, "idempotency_key": id})))
	if err != nil {
		return errors.New("invalid SMS request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.Config.SMSToken)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("SMS provider unavailable")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return errors.New("SMS provider rejected the message")
	}
	return nil
}
