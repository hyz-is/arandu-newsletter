package newsletter

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"math/big"
	"time"

	"github.com/arandu-io/framework/security"
	"github.com/arandu-io/framework/validation"
	hdatabase "github.com/arandu-io/hesape/database"
)

const (
	// maxCodeAttempts is how many times a code may be typed wrong.
	maxCodeAttempts = 5
	// codeInterval is the shortest time between two codes to one address.
	codeInterval = time.Minute
)

// SignUp is what a visitor typed on the application's form.
type SignUp struct {
	// List is the name of the list. It is the application's own constant and
	// never a value of the form; the list is made by the first sign-up.
	List string
	// Email and Name are the visitor's. The name is optional.
	Email, Name string
	// Accepted says the visitor accepted ConsentText, which is the sentence
	// beside the form's checkbox and is kept as it was read.
	Accepted    bool
	ConsentText string
	// Source says where the form is, such as "/novidades".
	Source string
}

// Subscribe takes a sign-up and sends a code of six digits to the address.
//
// It answers the same thing whether the address is new, already on the list or
// refused, so nobody learns from it who signed up. The application limits how
// often one visitor may call it.
func (s *Service) Subscribe(ctx context.Context, in SignUp) error {
	in.Email, in.Name, in.ConsentText, in.Source = NormalizeEmail(in.Email), oneLine(in.Name), oneLine(in.ConsentText), oneLine(in.Source)
	e := validation.Errors{}
	switch {
	case in.Email == "":
		e.Add("email", s.cfg.message("required"))
	case !validEmail(in.Email):
		e.Add("email", s.cfg.message("email"))
	}
	s.text(e, "name", in.Name, maxNameLen, false)
	if !in.Accepted || in.ConsentText == "" {
		e.Add("accepted", s.cfg.message("consent_absent"))
	}
	if e.Any() {
		return e
	}
	code, err := newCode()
	if err != nil {
		return err
	}
	//arandu:system-grant a visitor has no session; the tenant is Config.Tenant, and the act is the visitor's own sign-up
	g := security.SystemGrant(ActionSubscribe, s.cfg.Tenant)
	send := false
	err = hdatabase.Transaction(ctx, s.db, func(ctx context.Context) error {
		list, err := Lists(s.db).Where("name", "=", in.List).First(ctx, g)
		if err != nil {
			return err
		}
		if list == nil {
			if list, err = s.createList(ctx, g, in.List, ""); err != nil {
				return err
			}
		}
		row, err := Subscribers(s.db).Where("list_id", "=", list.ID).Where("email", "=", in.Email).First(ctx, g)
		if err != nil {
			return err
		}
		now := s.now()
		if row == nil {
			if row, err = s.newSubscriber(g, list.ID, in.Email); err != nil {
				return err
			}
		}
		if !row.MayAskAgain() || (row.CodeSentAt != nil && now.Sub(*row.CodeSentAt) < codeInterval) {
			return nil
		}
		// A confirmed contact keeps its own record. Anybody else's is this
		// sign-up's, which counts for nothing until the code comes back.
		if row.Status != StatusConfirmed {
			row.Origin, row.OriginNote, row.ConsentText = OriginForm, cut(in.Source, maxNoteLen), in.ConsentText
			if in.Name != "" {
				row.Name = in.Name
			}
		}
		expires := now.Add(s.cfg.CodeTTL)
		row.CodeHash, row.CodeSentAt, row.CodeExpiresAt, row.CodeAttempts = s.hashCode(row.ID, code), &now, &expires, 0
		row.UpdatedAt = now
		if _, err := row.Save(ctx, g); err != nil {
			return err
		}
		send = true
		return nil
	})
	if err != nil {
		// Two posts of one form arrive together and the second finds the row of
		// the first: the code of the first is already on its way.
		if s.justAsked(ctx, g, in) {
			return nil
		}
		return err
	}
	if !send {
		return nil
	}
	return s.cfg.Mailer.SendCode(ctx, CodeMessage{To: in.Email, Name: in.Name, List: in.List, Code: code, Valid: s.cfg.CodeTTL})
}

func (s *Service) justAsked(ctx context.Context, g security.Grant, in SignUp) bool {
	list, err := Lists(s.db).Where("name", "=", in.List).First(ctx, g)
	if err != nil || list == nil {
		return false
	}
	row, err := Subscribers(s.db).Where("list_id", "=", list.ID).Where("email", "=", in.Email).First(ctx, g)
	return err == nil && row != nil && row.CodeSentAt != nil && s.now().Sub(*row.CodeSentAt) < codeInterval
}

// Confirm takes the code back and puts the person on the list. A person who
// had left every list is back on this one only.
func (s *Service) Confirm(ctx context.Context, list, email, code string) error {
	email = NormalizeEmail(email)
	//arandu:system-grant a visitor has no session; the tenant is Config.Tenant, and the code proves the address is the visitor's
	g := security.SystemGrant(ActionSubscribe, s.cfg.Tenant)
	refused := s.refuse("code", "code")
	home, err := Lists(s.db).Where("name", "=", list).First(ctx, g)
	if err != nil {
		return err
	}
	if home == nil {
		return refused
	}
	row, err := Subscribers(s.db).Where("list_id", "=", home.ID).Where("email", "=", email).First(ctx, g)
	if err != nil {
		return err
	}
	now := s.now()
	if row == nil || row.CodeHash == "" || row.CodeExpiresAt == nil || !row.CodeExpiresAt.After(now) || row.CodeAttempts >= maxCodeAttempts {
		return refused
	}
	// The attempt is counted before the code is compared, and only by whoever
	// read the count it stands at: guesses sent together do not share one.
	n, err := Subscribers(s.db).WhereKey(row.ID).Where("code_attempts", "=", row.CodeAttempts).Where("code_hash", "=", row.CodeHash).
		Update(ctx, g, map[string]any{"code_attempts": row.CodeAttempts + 1})
	if err != nil {
		return err
	}
	if n == 0 || subtle.ConstantTimeCompare([]byte(row.CodeHash), []byte(s.hashCode(row.ID, code))) != 1 {
		return refused
	}
	return hdatabase.Transaction(ctx, s.db, func(ctx context.Context) error {
		row.Confirm(now)
		if _, err := row.Save(ctx, g); err != nil {
			return err
		}
		if _, err := Lists(s.db).WhereKey(home.ID).Update(ctx, g, map[string]any{"synced_at": nil}); err != nil {
			return err
		}
		return s.record(ctx, g, "newsletter.contact_confirmed", "newsletter_subscriber", row.ID, "Newsletter sign-up confirmed", nil)
	})
}

func newCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n), nil
}

// hashCode is keyed, because six digits hashed without a key are read back in a
// moment by whoever has the table.
func (s *Service) hashCode(id, code string) string {
	mac := hmac.New(sha256.New, s.cfg.Key)
	mac.Write([]byte("newsletter:code:" + id + ":" + code))
	return hex.EncodeToString(mac.Sum(nil))
}
