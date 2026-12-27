package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/pradiptac/officeflow/services/dms/internal/platform/mailer"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/measure"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/postgres"
	"github.com/pradiptac/officeflow/services/dms/internal/platform/secret"
	"github.com/pradiptac/officeflow/services/dms/internal/tenancy"
)

const longestSubject = 150

const (
	lease          = 2 * time.Minute // more than sending one email can take
	longestPause   = time.Minute     // while the mail server is away
	triesIfRefused = 3               // if it says that it will never take this one
	triesAtMost    = 30              // more than a day
	perConnection  = 50              // some servers want a new one from time to time
)

// Worker sends the emails of the outbox. It writes down that one was sent after the mail
// server has taken it. If it dies just between, the email is sent again with the same ID.
type Worker struct {
	db     *postgres.DB
	server mailer.Server
	keys   *secret.Keys
	base   *url.URL
	log    *slog.Logger
	away   atomic.Pointer[error] // why the mail server cannot be reached
}

// NewWorker needs a database connection with the role dms_worker. keys opens the codes that
// package links has sealed.
func NewWorker(db *postgres.DB, server mailer.Server, keys *secret.Keys, base *url.URL, log *slog.Logger) *Worker {
	return &Worker{db: db, server: server, keys: keys, base: base, log: log}
}

// Check tells whether the mail server could be used the last time. It does not ask it.
func (w *Worker) Check(context.Context) error {
	if err := w.away.Load(); err != nil {
		return *err
	}
	return nil
}

// Run looks for emails until ctx ends.
func (w *Worker) Run(ctx context.Context, every time.Duration) {
	pause := every
	for ctx.Err() == nil {
		if err := w.Look(ctx); err != nil && ctx.Err() == nil {
			pause = min(2*pause, max(every, longestPause))
			w.log.WarnContext(ctx, "emails wait", "error", err, "next_try_seconds", int(pause.Seconds()))
		} else {
			pause = every
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

// Look sends all emails that are due. While the mail server is away it changes nothing, so
// that they leave as soon as it is back. Several workers can do this at once.
func (w *Worker) Look(ctx context.Context) error {
	var last uuid.UUID // the tenant whose turn it was
	for {
		due, err := w.db.EmailsDue(ctx)
		if err != nil || !due {
			return err
		}
		c, err := w.server.Connect(ctx)
		if err != nil {
			err = fmt.Errorf("the mail server cannot be used: %w", err)
			w.away.Store(&err)
			return err
		}
		w.away.Store(nil)
		var more bool
		for range perConnection {
			var e postgres.Email
			if e, err = w.db.ClaimEmail(ctx, last, lease); errors.Is(err, pgx.ErrNoRows) {
				more, err = false, nil
				break
			}
			if err == nil {
				more, last = true, e.Tenant
				err = w.deliver(ctx, c, e)
			}
			if err != nil {
				break
			}
		}
		c.Close()
		if err != nil || !more {
			return err
		}
	}
}

// deliver returns an error if the connection or the database cannot be used any more.
func (w *Worker) deliver(ctx context.Context, c *mailer.Connection, e postgres.Email) error {
	compose := w.compose
	if e.Code != nil {
		compose = w.composeCode
	}
	to, content, err := compose(ctx, e)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil { // one that cannot be written must not hold up the others
		w.log.ErrorContext(ctx, "an email cannot be written", "tenant_id", e.Tenant, "id", e.ID, "error", err)
		return w.again(ctx, e, "it could not be written", false)
	}
	if to == "" {
		return w.settle(ctx, e, `state = 'dropped', ended_at = now()`)
	}
	ctx = context.WithoutCancel(ctx) // from here on it is finished, even if the worker should stop
	began := time.Now()
	err = c.Send(to, content)
	measure.Job(ctx, "email", began, err)
	if err == nil {
		return w.settle(ctx, e, `state = 'sent', ended_at = now(), problem = ''`)
	}
	if answer, ok := errors.AsType[mailer.Refused](err); ok {
		return w.again(ctx, e, answer.Error(), answer.Forever())
	}
	return errors.Join(err, w.again(ctx, e, "the connection to the mail server broke", false))
}

// again tries an email later, after longer and longer pauses, or gives up.
func (w *Worker) again(ctx context.Context, e postgres.Email, problem string, forever bool) error {
	if forever && e.Attempt >= triesIfRefused || e.Attempt >= triesAtMost {
		return w.settle(ctx, e, `state = 'failed', ended_at = now(), problem = $4`, problem)
	}
	return w.settle(ctx, e, `next_try_at = now() + least(interval '1 minute' * 2 ^ least(attempts - 1, 10), interval '1 hour'), problem = $4`, problem)
}

// settle writes down what became of an email, unless another worker has it now.
func (w *Worker) settle(ctx context.Context, e postgres.Email, change string, args ...any) error {
	table, key := "notification_emails", "notification_id"
	if e.Code != nil {
		table, key = "external_link_codes", "id"
	}
	return w.db.InTenant(ctx, e.Tenant, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE `+table+` SET `+change+` WHERE tenant_id = $1 AND `+key+` = $2 AND attempts = $3 AND state = 'waiting'`,
			append([]any{e.Tenant, e.ID, e.Attempt}, args...)...)
		return err
	})
}

// compose writes the email, or returns no address if nobody needs it any more: the person has
// read the message or does not want emails, somebody else was faster, or they may no
// longer see the document.
func (w *Worker) compose(ctx context.Context, e postgres.Email) (to string, content []byte, err error) {
	err = w.db.InTenant(ctx, e.Tenant, func(tx pgx.Tx) error {
		var user uuid.UUID
		var kind string
		if err := tx.QueryRow(ctx, `SELECT user_id, kind FROM notifications WHERE tenant_id = $1 AND id = $2`, e.Tenant, e.ID).Scan(&user, &kind); err != nil {
			return err
		}
		args := []any{e.Tenant, e.ID}
		may, err := visible(ctx, tx, e.Tenant, user, &args)
		if err != nil {
			return err
		}
		if kind == Shared {
			to, content, err = w.composeShares(ctx, tx, e, user, may, args)
			return err
		}
		var f facts
		var created time.Time
		err = tx.QueryRow(ctx, `
			SELECT n.kind, n.created_at, coalesce(k.kind, ''), coalesce(k.escalated, false), coalesce(i.state, q.state, ''), coalesce(s.name, ''), coalesce(d.number, ''), CASE d.classification WHEN 'internal' THEN d.title ELSE '' END,
				coalesce(to_char(s.due_at AT TIME ZONE coalesce((SELECT time_zone FROM document_settings WHERE tenant_id = $1), 'UTC'), 'FMDD FMMonth YYYY'), ''), n.document_id, coalesce(n.instance_id, n.request_id),
				coalesce(to_char(q.due_at AT TIME ZONE coalesce((SELECT time_zone FROM document_settings WHERE tenant_id = $1), 'UTC'), 'FMDD FMMonth YYYY'), '')
			FROM notifications n`+joins+`
			JOIN users u ON u.tenant_id = n.tenant_id AND u.id = n.user_id
			LEFT JOIN notification_preferences p ON p.tenant_id = n.tenant_id AND p.user_id = n.user_id
			WHERE n.tenant_id = $1 AND n.id = $2 AND n.read_at IS NULL AND u.status <> 'disabled'
				AND coalesce(CASE n.kind WHEN 'finished' THEN p.email_results WHEN 'destruction_answer' THEN p.email_results WHEN 'comment' THEN p.email_comments ELSE p.email_tasks END, true) AND `+current+` AND `+may, args...).
			Scan(&f.kind, &created, &f.task, &f.escalated, &f.state, &f.step, &f.number, &f.title, &f.due, &f.document, &f.about, &f.destroyed)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		f.tenant, f.url = e.TenantName, func(path string) string { return tenancy.URL(w.base, e.Slug, path) }
		subject, text := f.words()
		to = e.Address
		content, err = mailer.Email{ID: e.ID.String() + "@" + w.base.Hostname(), From: w.server.From, FromName: e.TenantName, To: to, Subject: subject, Text: text, Date: created}.Bytes()
		return err
	})
	return to, content, err
}

// composeShares writes one email about everything that was shared with somebody lately. The
// messages that it stands for are found again if it has to be written again.
func (w *Worker) composeShares(ctx context.Context, tx pgx.Tx, e postgres.Email, user uuid.UUID, may string, args []any) (to string, content []byte, err error) {
	if e.Attempt == 1 { // later it could be a second copy of an email that has arrived
		// Those that another worker has now, or that were tried before, stay emails of their own.
		if _, err := tx.Exec(ctx, `
			WITH others AS (
				SELECT o.notification_id FROM notification_emails o JOIN notifications n ON n.tenant_id = o.tenant_id AND n.id = o.notification_id
				WHERE o.tenant_id = $1 AND o.notification_id <> $2 AND o.state = 'waiting' AND o.attempts = 0 AND n.user_id = $3 AND n.kind = 'shared'
				FOR UPDATE OF o SKIP LOCKED
			)
			UPDATE notification_emails o SET state = 'dropped', ended_at = now(), sent_with = $2 FROM others WHERE o.tenant_id = $1 AND o.notification_id = others.notification_id`,
			e.Tenant, e.ID, user); err != nil {
			return "", nil, err
		}
	}
	args = append(args, user)
	rows, err := tx.Query(ctx, `
		SELECT d.id, d.number, CASE d.classification WHEN 'internal' THEN d.title ELSE '' END, coalesce(nullif(a.display_name, ''), 'Somebody')
		FROM notifications n`+joins+`
		JOIN notification_emails o ON o.tenant_id = n.tenant_id AND o.notification_id = n.id
		JOIN users u ON u.tenant_id = n.tenant_id AND u.id = n.user_id
		JOIN users a ON a.tenant_id = n.tenant_id AND a.id = n.from_user_id
		LEFT JOIN notification_preferences p ON p.tenant_id = n.tenant_id AND p.user_id = n.user_id
		WHERE n.tenant_id = $1 AND $2 IN (n.id, o.sent_with) AND n.user_id = $`+strconv.Itoa(len(args))+` AND n.kind = 'shared' AND n.read_at IS NULL
			AND u.status <> 'disabled' AND coalesce(p.email_shares, true) AND `+current+` AND `+may+` ORDER BY n.id`, args...)
	if err != nil {
		return "", nil, err
	}
	shares, err := pgx.CollectRows(rows, pgx.RowToStructByPos[sharedDocument])
	if err != nil || len(shares) == 0 {
		return "", nil, err
	}
	subject, text := wordsAboutShares(shares, e.TenantName, func(path string) string { return tenancy.URL(w.base, e.Slug, path) })
	content, err = mailer.Email{ID: e.ID.String() + "@" + w.base.Hostname(), From: w.server.From, FromName: e.TenantName, To: e.Address, Subject: subject, Text: text, Date: time.Now()}.Bytes()
	return e.Address, content, err
}

// CodePurpose is what the code of a visitor is sealed for.
func CodePurpose(id uuid.UUID) string { return "code " + id.String() }

// composeCode writes the email with the code of a visitor. It says nothing about the document.
func (w *Worker) composeCode(_ context.Context, e postgres.Email) (string, []byte, error) {
	code, err := w.keys.Open(e.Code, CodePurpose(e.ID))
	if err != nil {
		return "", nil, err
	}
	lines := []string{"Your code: " + string(code), "", "Somebody entered your email address to open a document of " + e.TenantName + ".",
		"Type the code there. It can be used once, within ten minutes after it was requested.", "", "If it was not you, do nothing, and do not tell the code to anybody."}
	content, err := mailer.Email{ID: e.ID.String() + "@" + w.base.Hostname(), From: w.server.From, FromName: e.TenantName, To: e.Address,
		Subject: "Your code to open a document", Text: strings.Join(lines, "\r\n") + "\r\n", Date: time.Now()}.Bytes()
	return e.Address, content, err
}

// facts are what an email can mention. The title is empty for confidential documents:
// emails are not encrypted on their whole way, and other people may see them.
type facts struct {
	kind, task, state string
	escalated         bool
	step              string
	number, title     string
	due, tenant       string
	document, about   *uuid.UUID // about: the workflow or the request
	destroyed         string     // the first possible day
	url               func(path string) string
}

func (f facts) words() (string, string) {
	if f.document == nil {
		return f.several()
	}
	paper, path := strings.TrimSpace(f.number+" "+f.title), "/documents/"+f.document.String()
	var what, sentence string
	switch f.kind {
	case Task, Overdue:
		what, sentence = "To "+f.task, "Please "+map[string]string{"approve": "approve this document, or say why not.", "review": "review this document.", "correct": "correct this document. It was sent back to you."}[f.task]
		switch {
		case f.task == "": // for the person who has started it
			what, sentence = "Overdue", "An answer about this document is overdue."
		case f.kind == Overdue:
			what, sentence = "Overdue, to "+f.task, "This is overdue. "+sentence
		case f.escalated:
			sentence += " It comes to you because others have not answered in time."
		}
	case Stuck:
		path = "/workflows/" + f.about.String()
		what, sentence = "Nobody found", "The DMS did not find enough people for a step of a workflow. Please add somebody."
	case Comment: // who wrote it, and what, is not for an email
		what, sentence = "New comment", "Somebody has written a comment about this document. More may have come since. The next email comes only after you have opened it."
	case Finished:
		what = map[string]string{"approved": "Approved", "completed": "Completed", "rejected": "Rejected", "cancelled": "Cancelled"}[f.state]
		sentence = "The workflow of this document has ended: " + strings.ToLower(what) + "."
	}
	lines := []string{sentence, "", "Document: " + paper}
	if f.step != "" {
		lines = append(lines, "Step: "+f.step)
	}
	if f.due != "" {
		lines = append(lines, "Due on: "+f.due)
	}
	lines = append(lines, "", "Open it: "+f.url(path), "", "-- ", f.tenant+", document management", "Choose which emails you get: "+f.url("/messages"))
	return cut(what + ": " + paper), strings.Join(lines, "\r\n") + "\r\n"
}

// cut keeps a subject short. The text has the whole title.
func cut(subject string) string {
	if letters := []rune(subject); len(letters) > longestSubject {
		return string(letters[:longestSubject-1]) + "…"
	}
	return subject
}

const mostNamed = 20 // documents in one email

// sharedDocument has no title if it is confidential.
type sharedDocument struct {
	ID                  uuid.UUID
	Number, Title, From string
}

func (s sharedDocument) name() string { return strings.TrimSpace(s.Number + " " + s.Title) }

func wordsAboutShares(shares []sharedDocument, tenant string, url func(path string) string) (string, string) {
	subject, path := "Shared with you: "+shares[0].name(), "/documents/"+shares[0].ID.String()
	lines := []string{shares[0].From + " has shared a document with you.", "", "Document: " + shares[0].name()}
	if len(shares) > 1 {
		subject, path = strconv.Itoa(len(shares))+" documents were shared with you", "/documents?place=shared"
		lines = []string{"These documents were shared with you:", ""}
		for _, s := range shares[:min(len(shares), mostNamed)] {
			lines = append(lines, "- "+s.name()+", by "+s.From)
		}
		if more := len(shares) - mostNamed; more > 0 {
			lines = append(lines, "- and "+strconv.Itoa(more)+" more")
		}
	}
	lines = append(lines, "", "Open it: "+url(path), "", "-- ", tenant+", document management", "Choose which emails you get: "+url("/messages"))
	return cut(subject), strings.Join(lines, "\r\n") + "\r\n"
}

// several writes an email about more than one document. It names none of them.
func (f facts) several() (string, string) {
	var subject, sentence, path string
	switch f.kind {
	case Ending:
		subject, sentence, path = "Retention periods end soon", "The retention period of some documents ends within 30 days. Nothing is deleted by itself. Please look at them in time.", "/documents?place=ending"
	case EndingOwn:
		subject, sentence, path = "Retention periods of your documents end soon", "The retention period of some documents that you own ends within 30 days. Nothing is deleted by itself, but afterwards somebody can ask to destroy them.", "/documents?place=my-ending"
	case Destruction:
		subject, sentence, path = "To approve: destroy documents", "Somebody asks to destroy documents for good. Please look at them, and approve or reject the request.", "/retention/destruction/"+f.about.String()
	case DestructionAnswer:
		subject = map[string]string{"approved": "Approved: destroy documents", "rejected": "Rejected: destroy documents", "cancelled": "Stopped: destroy documents"}[f.state]
		sentence = map[string]string{"approved": "The request to destroy documents was approved.", "rejected": "The request to destroy documents was rejected. They stay.", "cancelled": "The destruction of documents was stopped."}[f.state]
		path = "/retention/destruction/" + f.about.String()
	case DestructionOwn:
		subject, sentence, path = "Documents of yours will be destroyed", "Documents that you own will be destroyed for good, not before "+f.destroyed+". If one of them is still needed, tell your records manager in time.", "/documents?place=my-destruction"
	}
	lines := []string{sentence, "", "Open it: " + f.url(path), "", "-- ", f.tenant + ", document management", "Choose which emails you get: " + f.url("/messages")}
	return subject, strings.Join(lines, "\r\n") + "\r\n"
}
