package mailer

import (
	"bytes"
	"html/template"

	filereader "ofm_backend/internal/file_reader"
)

// RenderTemplate loads one HTML template from disk and renders it with the
// provided data.
func RenderTemplate(fileName string, data any) (string, error) {
	raw, err := filereader.GetHTMLTempalate(fileName)
	if err != nil {
		return "", err
	}

	tpl, err := template.New(fileName).Parse(raw)
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	if err := tpl.Execute(&buf, data); err != nil {
		return "", err
	}

	return buf.String(), nil
}
