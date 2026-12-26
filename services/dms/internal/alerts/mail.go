package alerts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer"
)

const (
	sending = 2 * time.Minute // for one round with all its emails; as long as nobody else sends
	mostOf  = 50              // lines in each part of an email
)

// alert is a finding that has been written down.
type alert struct {
	id            uuid.UUID
	kind, program string
	tenant        string // its name
	facts         facts
	begun         time.Time
	told, over    bool
}

type facts struct {
	Count    int64    `json:"count"`
	Requests int64    `json:"requests"`
	Percent  int      `json:"percent"`
	Services []string `json:"services"`
	EndsOn   string   `json:"ends_on"`
}

func (a alert) urgent() bool { return slices.Contains(urgent, a.kind) }

// message is one email to all operators. Every one has everything that is open, so that nobody
// has to put the picture together from several.
type message struct {
	alerts []alert
	to     []string
}

// compose decides whether it is time for an email, and says that it is being sent.
//   - Something urgent has been there for two minutes, or for another day.
//   - Something else is new, or has been there for another week, and the last email with such
//     things was a day ago.
//   - Something urgent is over.
//
// It must still be wrong at this moment: a program that only starts again is no news.
// There are at least ten minutes between two emails.
func compose(ctx context.Context, tx pgx.Tx) (*message, error) {
	var due bool
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(w.mailed_at < now() - interval '10 minutes', true) AND EXISTS (SELECT FROM operators WHERE active) AND EXISTS (
			SELECT FROM platform_alerts a, LATERAL (SELECT a.kind = ANY ($1) AS urgent) k WHERE CASE
				WHEN a.ended_at IS NOT NULL THEN k.urgent AND a.told_at IS NOT NULL AND NOT a.over_told
				WHEN a.seen_at < now() THEN false -- not in this round: perhaps it is over
				WHEN k.urgent THEN a.begun_at < now() - interval '2 minutes' AND coalesce(a.told_at < now() - interval '1 day', true)
				ELSE coalesce(w.collected_at < now() - interval '1 day', true) AND coalesce(a.told_at < now() - interval '7 days', true) END)
		FROM platform_watch w`, urgent).Scan(&due); err != nil || !due {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT a.id, a.kind, a.program, coalesce(t.name, ''), a.facts, a.begun_at, a.told_at IS NOT NULL, a.ended_at IS NOT NULL
		FROM platform_alerts a LEFT JOIN tenants t ON t.id = a.tenant_id
		WHERE a.ended_at IS NULL AND (a.seen_at = now() OR a.told_at IS NOT NULL) OR a.told_at IS NOT NULL AND NOT a.over_told
		ORDER BY a.kind = ANY ($1) DESC, a.begun_at, a.id`, urgent)
	if err != nil {
		return nil, err
	}
	m := &message{}
	if m.alerts, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (a alert, err error) {
		return a, r.Scan(&a.id, &a.kind, &a.program, &a.tenant, &a.facts, &a.begun, &a.told, &a.over)
	}); err != nil {
		return nil, err
	}
	if rows, err = tx.Query(ctx, `SELECT email FROM operators WHERE active ORDER BY id`); err != nil {
		return nil, err
	}
	if m.to, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE platform_watch SET lease_until = now() + $1`, sending)
	return m, err
}

// tell sends the email to everybody and then writes down that it did. If that is not possible,
// it is sent again: twice is better than never.
func (w *Watcher) tell(ctx context.Context, m *message) error {
	taken, err := w.send(ctx, m)
	w.reached(ctx, err)
	// Even if the program ends now.
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if taken == 0 { // the next round tries it again
		return errors.Join(err, w.db.InPlatform(end, func(tx pgx.Tx) error {
			_, err := tx.Exec(end, `UPDATE platform_watch SET lease_until = NULL`)
			return err
		}))
	}
	w.log.InfoContext(ctx, "operators were told", "alerts", len(m.alerts), "emails", taken)
	var told, over []uuid.UUID
	var others bool
	for _, a := range m.alerts {
		if a.over {
			over = append(over, a.id)
			continue
		}
		told, others = append(told, a.id), others || !a.urgent()
	}
	return errors.Join(err, w.db.InPlatform(end, func(tx pgx.Tx) error {
		batch := &pgx.Batch{}
		batch.Queue(`UPDATE platform_watch SET lease_until = NULL, mailed_at = now(), collected_at = CASE WHEN $1 THEN now() ELSE collected_at END`, others) // first, as in Look
		batch.Queue(`UPDATE platform_alerts SET told_at = now() WHERE id = ANY ($1)`, told)
		batch.Queue(`UPDATE platform_alerts SET over_told = true WHERE id = ANY ($1)`, over)
		return tx.SendBatch(end, batch).Close()
	}))
}

// send returns how many emails the server has taken. One address that does not work must not
// stop the others.
func (w *Watcher) send(ctx context.Context, m *message) (taken int, err error) {
	c, err := w.server.Connect(ctx)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	subject, text := m.words(w.base.Scheme + "://platform." + w.base.Host)
	id := uuid.NewV4().String()
	var problems []error
	for i, to := range m.to {
		content, err := mailer.Email{ID: fmt.Sprintf("%s.%d@%s", id, i, w.base.Hostname()), From: w.server.From, FromName: "DMS operation", To: to, Subject: subject, Text: text, Date: time.Now()}.Bytes()
		if err == nil {
			err = c.Send(to, content)
		}
		if err == nil {
			taken++
			continue
		}
		if _, ok := errors.AsType[mailer.Refused](err); !ok {
			return taken, errors.Join(append(problems, err)...)
		}
		problems = append(problems, err)
		w.log.WarnContext(ctx, "an operator cannot be told by email", "error", err)
	}
	if taken == 0 {
		return 0, errors.Join(problems...)
	}
	return taken, nil
}

// words returns the subject and the text.
func (m *message) words(website string) (subject, text string) {
	var fresh, open, over []alert
	var pressing int
	for _, a := range m.alerts {
		switch {
		case a.over:
			over = append(over, a)
			continue
		case a.told:
			open = append(open, a)
		default:
			fresh = append(fresh, a)
		}
		if a.urgent() {
			pressing++
		}
	}
	first := slices.Concat(fresh, open)
	switch {
	case len(first) == 0:
		subject = "Everything works again"
	case pressing == 0 && slices.ContainsFunc(over, alert.urgent):
		subject = "Nothing urgent any more"
	case pressing == 0 && len(first) == 1:
		subject = "To look at: " + first[0].line()
	case pressing == 0:
		subject = fmt.Sprintf("To look at: %d things", len(first))
	case pressing == 1:
		subject = "Urgent: " + first[slices.IndexFunc(first, alert.urgent)].line()
	default:
		subject = fmt.Sprintf("Urgent: %d problems", pressing)
	}
	if runes := []rune(subject); len(runes) > 150 {
		subject = string(runes[:149]) + "…"
	}
	var b strings.Builder
	for _, part := range []struct {
		title string
		list  []alert
	}{{"New", fresh}, {"Still there", open}, {"Over", over}} {
		if len(part.list) == 0 {
			continue
		}
		b.WriteString(part.title + ":\r\n")
		for i, a := range part.list {
			if i == mostOf {
				fmt.Fprintf(&b, "- and %d more\r\n", len(part.list)-mostOf)
				break
			}
			fmt.Fprintf(&b, "- %s (since %s UTC)\r\n", a.line(), a.begun.UTC().Format("2 January, 15:04"))
		}
		b.WriteString("\r\n")
	}
	b.WriteString("Details: " + website + "/health\r\n\r\nYou get this email because you are an operator of this platform. What is urgent comes at once, everything else at most once a day.\r\n")
	return subject, b.String()
}

var programNames = map[string]string{"api": "website", "worker": "worker", "provisioner": "setup program", "platform": "administration"}

var serviceNames = map[string]string{"postgres": "database", "valkey": "cache", "staging": "place for uploads", "solr": "search", "clamav": "virus scanner", "signatures": "new virus signatures", "mail": "mail server",
	"reader": "text reader", "keycloak": "sign-in service", "alerts": "search for problems"}

// sentences has words for one and for several. # is the number.
var sentences = map[string][2]string{
	"program_silent":             {"The program “@” gives no sign of life"},
	"program_degraded":           {"The program “@” cannot reach: %"},
	"many_errors":                {"The program “@” answers with errors: # of * requests in five minutes"},
	"slow":                       {"The program “@” is slow: # of * requests in five minutes took longer than two seconds"},
	"disk_full":                  {"The disk is almost full: % of it is used"},
	"backup_late":                {"The last complete backup is older than a day, or there is none"},
	"list_late":                  {"The list of destroyed documents was not stored for more than an hour"},
	"log_changed":                {"Somebody has changed a log afterwards. See “When the logs do not fit” in docs/SECURITY.md"},
	"certificates_ending":        {"The connections between the programs end on %. Before that somebody must run scripts/secrets.sh certificates"},
	"website_certificate_ending": {"The certificate of the website ends on %. Then browsers warn everybody. It should have been renewed already: see “HTTPS” in docs/PRODUCTION.md"},
	"log_late":                   {"New entries of the logs are not protected against changes at the moment"},
	"failed_logins":              {"Many logins fail: # in five minutes. Perhaps somebody tries out passwords"},
	"refused_links":              {"Many requests with wrong links, passwords or codes: # in five minutes. Perhaps somebody tries them out"},
	"upload_waiting":             {"1 upload waits to be stored", "# uploads wait to be stored"},
	"upload_failed":              {"1 upload could not be stored", "# uploads could not be stored"},
	"upload_infected":            {"1 upload has a virus and is locked away", "# uploads have a virus and are locked away"},
	"storage_leftover":           {"1 unused file cannot be removed from the storage", "# unused files cannot be removed from the storage"},
	"storage_finding":            {"1 file in the storage is missing, changed or unknown", "# files in the storage are missing, changed or unknown"},
	"check_incomplete":           {"The last check of the storage was not complete"},
	"check_late":                 {"The daily check of the storage is late"},
	"read_back_late":             {"1 file was not read again for more than 45 days", "# files were not read again for more than 45 days"},
	"destruction_unconfirmed":    {"1 destroyed file is not confirmed to be gone", "# destroyed files are not confirmed to be gone"},
	"destruction_failing":        {"1 file could not be destroyed yet", "# files could not be destroyed yet"},
	"destruction_late":           {"The destruction of 1 document is late", "The destruction of # documents is late"},
	"workflow_stuck":             {"1 workflow cannot go on by itself", "# workflows cannot go on by themselves"},
	"email_waiting":              {"1 email waits for the mail server", "# emails wait for the mail server"},
	"email_failed":               {"1 email could not be sent", "# emails could not be sent"},
	"search_refused":             {"The search does not accept 1 document", "The search does not accept # documents"},
	"search_late":                {"1 document waits for the search", "# documents wait for the search"},
	"search_check_late":          {"The daily check of the search is late"},
	"text_failed":                {"The text of 1 file could not be read", "The text of # files could not be read"},
	"text_waiting":               {"1 file waits for its text to be read", "# files wait for their text to be read"},
	"pages_failed":               {"The pages of 1 file could not be drawn", "The pages of # files could not be drawn"},
	"pages_waiting":              {"1 file waits for its pages to be drawn", "# files wait for their pages to be drawn"},
	"setup_waiting":              {"Setting up does not go on"},
	"storage_full":               {"The storage is full. Nobody there can upload files"},
	"subscription_ended":         {"The subscription has ended on %"},
	"storage_almost_full":        {"The storage is almost full"},
	"people_full":                {"All places for people are taken"},
	"subscription_ending":        {"The subscription ends soon, on %"},
}

// line says in one sentence what is wrong.
func (a alert) line() string {
	s := sentences[a.kind]
	text := s[0]
	if a.facts.Count > 1 && s[1] != "" {
		text = s[1]
	}
	if text == "" {
		text = a.kind
	}
	name := func(names map[string]string, key string) string {
		if n := names[key]; n != "" {
			return n
		}
		return key
	}
	var other string
	switch {
	case a.kind == "disk_full":
		other = strconv.Itoa(a.facts.Percent) + " %"
	case a.facts.EndsOn != "":
		other = a.facts.EndsOn
		if day, err := time.Parse(time.DateOnly, other); err == nil {
			other = day.Format("2 January 2006")
		}
	default:
		services := make([]string, len(a.facts.Services))
		for i, s := range a.facts.Services {
			services[i] = name(serviceNames, s)
		}
		other = strings.Join(services, ", ")
	}
	text = strings.NewReplacer("@", name(programNames, a.program), "#", strconv.FormatInt(a.facts.Count, 10), "*", strconv.FormatInt(a.facts.Requests, 10), "%", other).Replace(text)
	if a.tenant != "" {
		text = a.tenant + ": " + text
	}
	return text
}
