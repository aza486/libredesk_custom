package template

import (
	"bytes"
	"errors"
	"github.com/abhinavxd/libredesk/internal/dbutil"

	"fmt"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"strings"
	"text/template"

	"github.com/abhinavxd/libredesk/internal/template/models"
	"github.com/valyala/fasthttp"
)

const (
	// Built-in templates names stored in the database.
	TmplConversationAssigned = "Conversation assigned"
	TmplSLABreachWarning     = "SLA breach warning"
	TmplSLABreached          = "SLA breached"
	TmplCSATRequest          = "CSAT request"

	// Built-in templates fetched from memory stored in `static` directory.
	TmplResetPassword = "reset-password"
	TmplWelcome       = "welcome"

	// Template names for rendering.
	TmplBase    = "base"
	TmplContent = "content"
)

// RenderString renders Go template variables in the given content string
// without wrapping it in the base email template. Returns original content on any error.
func (m *Manager) RenderString(data any, content string) string {
	t, err := template.New("content").Funcs(m.funcMap).Parse(content)
	if err != nil {
		return content
	}
	var buf strings.Builder
	if err := t.Execute(&buf, data); err != nil {
		return content
	}
	return buf.String()
}

// RenderStoredTemplate fetches a template by name and renders its body with the provided data
// without wrapping it in the base email template.
func (m *Manager) RenderStoredTemplate(name string, data any) (string, error) {
	tmpl, err := m.getByName(name)
	if err != nil {
		return "", err
	}
	return m.RenderString(data, tmpl.Body), nil
}

// RenderEmailWithTemplate renders content inside the default outgoing email template.
func (m *Manager) RenderEmailWithTemplate(data any, content string) (string, error) {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	defaultTmpl, err := m.getDefaultOutgoingEmailTemplate()
	if err != nil {
		m.lo.Error("error fetching default outgoing email template", "category", dbutil.ErrorCategory(err))
	}

	if defaultTmpl.Body == "" {
		defaultTmpl.Body = `{{ template "content" . }}`
	}

	baseTemplate, err := template.New(TmplBase).Funcs(m.funcMap).Parse(defaultTmpl.Body)
	if err != nil {
		return "", fmt.Errorf("parsing base template: %s", dbutil.ErrorCategory(err))
	}

	contentTemplate, err := template.New(TmplContent).Funcs(m.funcMap).Parse(content)
	if err != nil {
		return "", fmt.Errorf("parsing content template: %s", dbutil.ErrorCategory(err))
	}

	baseTemplate, err = baseTemplate.AddParseTree(TmplContent, contentTemplate.Tree)
	if err != nil {
		return "", fmt.Errorf("adding content template: %s", dbutil.ErrorCategory(err))
	}

	var rendered strings.Builder
	if err := baseTemplate.ExecuteTemplate(&rendered, TmplBase, data); err != nil {
		return "", fmt.Errorf("executing base template: %s", dbutil.ErrorCategory(err))
	}

	return rendered.String(), nil
}

// RenderEmailWithTemplateID renders content inside a specific outgoing email template.
// If templateID is 0, it falls back to the default outgoing email template.
func (m *Manager) RenderEmailWithTemplateID(data any, content string, templateID int) (string, error) {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	var (
		baseTmpl models.Template
		err      error
	)

	if templateID > 0 {
		baseTmpl, err = m.Get(templateID)
		if err != nil {
			var env envelope.Error
			if !errors.As(err, &env) || env.ErrorType != envelope.NotFoundError {
				return "", fmt.Errorf("fetching outgoing email template %d: %w", templateID, err)
			}
			// A signature may be deleted after a draft was saved or a reply
			// queued. Use the existing default rather than fail that reply.
			templateID = 0
		}

		// Only outgoing email templates may be used as the email wrapper.
		if templateID > 0 && baseTmpl.Type != TypeEmailOutgoing {
			return "", fmt.Errorf("template %d is not an outgoing email template", templateID)
		}
	}
	if templateID <= 0 {
		baseTmpl, err = m.getDefaultOutgoingEmailTemplate()
		if err != nil {
			m.lo.Error("error fetching default outgoing email template", "category", dbutil.ErrorCategory(err))
		}
	}

	if baseTmpl.Body == "" {
		baseTmpl.Body = `{{ template "content" . }}`
	}

	baseTemplate, err := template.New(TmplBase).Funcs(m.funcMap).Parse(baseTmpl.Body)
	if err != nil {
		return "", fmt.Errorf("parsing base template: %s", dbutil.ErrorCategory(err))
	}

	contentTemplate, err := template.New(TmplContent).Funcs(m.funcMap).Parse(content)
	if err != nil {
		return "", fmt.Errorf("parsing content template: %s", dbutil.ErrorCategory(err))
	}

	baseTemplate, err = baseTemplate.AddParseTree(TmplContent, contentTemplate.Tree)
	if err != nil {
		return "", fmt.Errorf("adding content template: %s", dbutil.ErrorCategory(err))
	}

	var rendered strings.Builder
	if err := baseTemplate.ExecuteTemplate(&rendered, TmplBase, data); err != nil {
		return "", fmt.Errorf("executing base template: %s", dbutil.ErrorCategory(err))
	}

	return rendered.String(), nil
}

// RenderStoredEmailTemplate fetches and renders an email template from the database, including subject and body and returns the rendered content.
func (m *Manager) RenderStoredEmailTemplate(name string, data any) (string, string, error) {
	tmpl, err := m.getByName(name)
	if err != nil {
		if err == ErrTemplateNotFound {
			return "", "", fmt.Errorf("template %s not found", name)
		}
		return "", "", err
	}

	executeSubjectTemplate := func(subject string) (string, error) {
		var sb strings.Builder
		subjectTmpl, err := template.New("subject").Funcs(m.funcMap).Parse(subject)
		if err != nil {
			return "", fmt.Errorf("parsing subject template: %s", dbutil.ErrorCategory(err))
		}
		if err := subjectTmpl.Execute(&sb, data); err != nil {
			return "", fmt.Errorf("executing subject template: %s", dbutil.ErrorCategory(err))
		}
		return sb.String(), nil
	}

	defaultTmpl, err := m.getDefaultOutgoingEmailTemplate()
	if err != nil {
		m.lo.Error("error fetching default outgoing email template", "category", dbutil.ErrorCategory(err))
	}

	if defaultTmpl.Body == "" {
		defaultTmpl.Body = `{{ template "content" . }}`
	}

	baseTemplate, err := template.New(TmplBase).Funcs(m.funcMap).Parse(defaultTmpl.Body)
	if err != nil {
		return "", "", fmt.Errorf("parsing base template: %s", dbutil.ErrorCategory(err))
	}

	contentTemplate, err := template.New(TmplContent).Funcs(m.funcMap).Parse(tmpl.Body)
	if err != nil {
		return "", "", fmt.Errorf("parsing content template: %s", dbutil.ErrorCategory(err))
	}

	baseTemplate, err = baseTemplate.AddParseTree(TmplContent, contentTemplate.Tree)
	if err != nil {
		return "", "", fmt.Errorf("adding content template: %s", dbutil.ErrorCategory(err))
	}

	var rendered strings.Builder
	if err := baseTemplate.ExecuteTemplate(&rendered, TmplBase, data); err != nil {
		return "", "", fmt.Errorf("executing base template: %s", dbutil.ErrorCategory(err))
	}

	subject, err := executeSubjectTemplate(tmpl.Subject.String)
	if err != nil {
		return "", "", err
	}

	return rendered.String(), subject, nil
}

// RenderInMemoryTemplate executes an in-memory template with data and returns the rendered content.
// This is for system emails like reset password and welcome email etc.
func (m *Manager) RenderInMemoryTemplate(name string, data interface{}) (string, error) {
	m.mutex.RLock()
	defer m.mutex.RUnlock()
	var buf bytes.Buffer
	if err := m.tpls.ExecuteTemplate(&buf, name, data); err != nil {
		return "", fmt.Errorf("executing in-memory template: %s", dbutil.ErrorCategory(err))
	}
	return buf.String(), nil
}

// RenderWebPage renders a template to the http.ResponseWriter with data.
func (m *Manager) RenderWebPage(ctx *fasthttp.RequestCtx, tmplFile string, data map[string]interface{}) error {
	m.mutex.RLock()
	defer m.mutex.RUnlock()
	ctx.SetContentType("text/html; charset=utf-8")
	ctx.SetStatusCode(fasthttp.StatusOK)
	// Add no-cache headers
	ctx.Response.Header.Set("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	ctx.Response.Header.Set("Pragma", "no-cache")
	ctx.Response.Header.Set("Expires", "0")
	if err := m.webTpls.ExecuteTemplate(ctx, tmplFile, data); err != nil {
		return fmt.Errorf("rendering web template: %s", dbutil.ErrorCategory(err))
	}
	return nil
}
