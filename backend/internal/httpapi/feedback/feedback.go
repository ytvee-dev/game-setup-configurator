package feedback

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pocketbase/pocketbase/core"
)

const maxBody = 16 << 10

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

type submission struct {
	RequestID string
	Type      string
	Rating    string
	Comment   string
	SKU       string
	RuleID    string
	AnswerID  string
}

type failure struct {
	status            int
	Code              string `json:"code"`
	Message           string `json:"message"`
	RequestID         string `json:"requestId"`
	Field             string `json:"field,omitempty"`
	Retryable         bool   `json:"retryable"`
	RetryAfterSeconds int    `json:"retryAfterSeconds,omitempty"`
}

func reject(status int, code, message, field string) *failure {
	return &failure{status: status, Code: code, Message: message, Field: field}
}

func post(event *core.RequestEvent, store *lifecycle) error {
	event.Response.Header().Set("Cache-Control", "no-store")
	input, problem := readSubmission(event.Response, event.Request)
	if problem != nil {
		return sendFailure(event, input.RequestID, problem)
	}
	if store == nil {
		return sendFailure(event, input.RequestID, unavailable())
	}
	id, problem := store.save(input, time.Now())
	if problem != nil {
		return sendFailure(event, input.RequestID, problem)
	}
	return event.JSON(http.StatusCreated, map[string]string{"id": id, "requestId": input.RequestID})
}

func sendFailure(event *core.RequestEvent, requestID string, problem *failure) error {
	problem.RequestID = requestID
	if problem.RetryAfterSeconds > 0 {
		event.Response.Header().Set("Retry-After", strconv.Itoa(problem.RetryAfterSeconds))
	}
	return event.JSON(problem.status, problem)
}

func readSubmission(response http.ResponseWriter, request *http.Request) (submission, *failure) {
	var input submission
	if !allowsOrigin(request) {
		return input, reject(403, "invalid_origin", "Отправьте обращение со страницы приложения.", "")
	}
	mediaType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return input, reject(415, "invalid_content_type", "Ожидается запрос в формате JSON.", "")
	}
	body, err := io.ReadAll(http.MaxBytesReader(response, request.Body, maxBody))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return input, reject(413, "body_too_large", "Размер обращения превышает допустимый.", "")
	}
	var fields map[string]json.RawMessage
	if err != nil || !utf8.Valid(body) || json.Unmarshal(body, &fields) != nil || fields == nil {
		return input, reject(400, "invalid_json", "Ожидается один объект JSON.", "")
	}
	read := func(name string, target *string) *failure {
		raw, present := fields[name]
		if !present {
			return nil
		}
		delete(fields, name)
		if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, target) != nil {
			return reject(400, "invalid_type", "Ожидается строка.", name)
		}
		*target = strings.TrimSpace(*target)
		return nil
	}
	var id string
	if problem := read("requestId", &id); problem != nil {
		return input, problem
	}
	if !requestIDPattern.MatchString(id) {
		return input, reject(422, "invalid_value", "Укажите допустимый идентификатор запроса.", "requestId")
	}
	input.RequestID = id
	for _, field := range []struct {
		name  string
		value *string
	}{
		{"type", &input.Type}, {"rating", &input.Rating}, {"comment", &input.Comment},
		{"sku", &input.SKU}, {"ruleId", &input.RuleID}, {"answerId", &input.AnswerID},
	} {
		if problem := read(field.name, field.value); problem != nil {
			return input, problem
		}
	}
	if len(fields) != 0 {
		return input, reject(400, "unknown_field", "Запрос содержит неподдерживаемые поля.", "")
	}
	return input, input.validate()
}

func allowsOrigin(request *http.Request) bool {
	if request.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	origin := request.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	return err == nil && strings.EqualFold(parsed.Host, request.Host) &&
		(parsed.Scheme == "https" || parsed.Scheme == "http")
}

func (input submission) validate() *failure {
	switch input.Type {
	case "rating":
		if input.Rating == "" {
			return reject(422, "required", "Укажите оценку.", "rating")
		}
		if input.Rating != "helpful" && input.Rating != "not_helpful" {
			return reject(422, "invalid_value", "Укажите допустимую оценку.", "rating")
		}
	case "specification", "compatibility":
		if input.Rating != "" {
			return reject(422, "invalid_value", "Оценка доступна только для отзыва об ответе.", "rating")
		}
		if input.Comment == "" {
			return reject(422, "required", "Опишите ошибку.", "comment")
		}
	default:
		return reject(422, "invalid_value", "Укажите допустимый тип обращения.", "type")
	}
	if utf8.RuneCountInString(input.Comment) > maxComment || strings.ContainsRune(input.Comment, 0) {
		return reject(422, "invalid_value", "Проверьте комментарий. Допустимо до 1000 символов.", "comment")
	}
	for _, field := range []struct{ name, value string }{
		{"sku", input.SKU}, {"ruleId", input.RuleID}, {"answerId", input.AnswerID},
	} {
		if utf8.RuneCountInString(field.value) > maxReference || strings.ContainsFunc(field.value, unicode.IsControl) {
			return reject(422, "invalid_value", "Проверьте идентификатор. Допустимо до 128 символов.", field.name)
		}
	}
	return nil
}
