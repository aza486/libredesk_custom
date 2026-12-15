package email

import (
	"context"
	"errors"
	"fmt"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"net/textproto"
	"strings"
	"testing"
)

func TestMailRequiredCredentialsFailBeforeTransport(t *testing.T) {
	for _, protocol := range []string{"plain", "login", "cram"} {
		for _, password := range []string{"", "enc:SYNTHETIC_BROKEN"} {
			if validateSMTPAuth(imodels.SMTPConfig{Username: "synthetic@example.test", AuthProtocol: protocol, Password: password}, nil) == nil {
				t.Fatal("missing authentication accepted")
			}
		}
	}
	for _, protocol := range []string{"", "none"} {
		if validateSMTPAuth(imodels.SMTPConfig{AuthProtocol: protocol}, nil) != nil {
			t.Fatal("intentional unauthenticated SMTP rejected")
		}
	}
	if _, err := New(nil, nil, Opts{Config: imodels.Config{AuthType: imodels.AuthTypeOAuth2, OAuth: &imodels.OAuthConfig{}}}); err == nil {
		t.Fatal("required empty OAuth accepted")
	}
	if validateSMTPAuth(imodels.SMTPConfig{AuthProtocol: "plain", Username: "synthetic", Password: "SYNTHETIC_PASSWORD"}, &imodels.OAuthConfig{}) != nil {
		t.Fatal("inactive OAuth block changed password authentication")
	}

	if validateIMAPAuth(imodels.AuthTypeOAuth2, nil, imodels.IMAPConfig{Username: "synthetic"}) == nil {
		t.Fatal("missing OAuth accepted")
	}
	if validateIMAPAuth("", nil, imodels.IMAPConfig{Username: "synthetic", Password: ""}) == nil {
		t.Fatal("missing IMAP credentials accepted")
	}
}
func TestMailTransportErrorsExcludePrivateServerResponses(t *testing.T) {
	const marker = "SYNTHETIC_PASSWORD_EMAIL_URL_HEADER_RESPONSE_BODY"
	for _, err := range []error{errors.New(marker), fmt.Errorf("%s: %w", marker, &textproto.Error{Code: 535, Msg: marker}), fmt.Errorf("%s: %w", marker, context.Canceled)} {
		safe := SafeTransportError(err)
		if safe == nil || strings.Contains(fmt.Sprintf("%+v", safe), marker) {
			t.Fatal("mail response leaked")
		}
		if errors.Is(err, context.Canceled) && !errors.Is(safe, context.Canceled) {
			t.Fatal("cancellation identity lost")
		}
	}
	safe := SafeTransportError(&textproto.Error{Code: 535, Msg: marker})
	var reply *textproto.Error
	if !errors.As(safe, &reply) || reply.Code != 535 {
		t.Fatal("SMTP status lost")
	}
	if SafeTransportError(nil) != nil {
		t.Fatal("successful operation changed")
	}
}
