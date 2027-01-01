package httpapi

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/api"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/auth"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/db/dbgen"
	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/mail"
)

// Codes sent by email: they confirm the address of a new account and allow setting a new password without the old one.

// Mailer prepares and sends letters in the background; *mail.Outbox is one.
type Mailer interface {
	// Add reports false when there is no room for another letter.
	Add(mail.Job) bool
}

const (
	codeRegister = "register"
	codeReset    = "reset"

	emailCodeTTL = time.Hour
	// emailCodeAttempts is how often one code may be tried. It is generous, because whoever wants to lock a person out
	// could use the attempts up: with 20^8 codes fifty guesses are still nothing.
	emailCodeAttempts = 50

	wrongEmailCode   = "the code is wrong, has expired or was already used"
	emailUnavailable = "email cannot be sent right now"
)

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// askForCode puts a letter in the queue, if the limits allow it. They count the same whether or not the address has an
// account. wait is over zero when there were too many; queued is false when the queue is full.
func (s *Server) askForCode(client, purpose, email string, letter mail.Job) (wait time.Duration, queued bool) {
	address := purpose + ":" + email
	for _, l := range []struct {
		limiter *auth.Limiter
		key     string
	}{{s.Limits.EmailAddress, address}, {s.Limits.EmailIP, client}, {s.Limits.EmailAll, ""}} {
		if wait, blocked := l.limiter.Blocked(l.key); blocked {
			return max(wait, time.Second), false
		}
	}
	if !s.Mail.Add(letter) {
		s.Logger.Error("the queue of emails is full")
		return 0, false
	}
	s.Limits.EmailAddress.Fail(address)
	s.Limits.EmailIP.Fail(client)
	s.Limits.EmailAll.Fail("")
	return 0, true
}

// newCode stores a fresh code for the address, in place of the one before, and returns it as it is written in the letter.
func (s *Server) newCode(ctx context.Context, purpose, email string) (string, error) {
	code, hash, err := auth.NewEmailCode()
	if err != nil {
		return "", err
	}
	now := s.now()
	if err := s.DB.PutEmailCode(ctx, dbgen.PutEmailCodeParams{
		Purpose: purpose, Email: email, CodeHash: hash, CreatedAt: now, ExpiresAt: now.Add(emailCodeTTL),
	}); err != nil {
		return "", fmt.Errorf("store a code: %w", err)
	}
	return code, nil
}

// Both letters store a code whether or not the address has an account, even if nobody is told the code: otherwise a wrong
// code would write to the database for one address and not for the other, and the time of the answer would tell them apart.

func (s *Server) registerLetter(email, language string) mail.Job {
	return func(ctx context.Context) (*mail.Message, error) {
		user, err := s.DB.GetUserByEmail(ctx, email)
		if err == nil {
			if _, err := s.newCode(ctx, codeRegister, email); err != nil {
				return nil, err
			}
			m := mail.AlreadyRegistered(email, user.Language)
			return &m, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("look up user: %w", err)
		}
		code, err := s.newCode(ctx, codeRegister, email)
		if err != nil {
			return nil, err
		}
		m := mail.RegisterCode(email, language, code)
		return &m, nil
	}
}

func (s *Server) resetLetter(email string) mail.Job {
	return func(ctx context.Context) (*mail.Message, error) {
		user, err := s.DB.GetUserByEmail(ctx, email)
		if errors.Is(err, pgx.ErrNoRows) {
			_, err := s.newCode(ctx, codeReset, email)
			return nil, err
		}
		if err != nil {
			return nil, fmt.Errorf("look up user: %w", err)
		}
		code, err := s.newCode(ctx, codeReset, email)
		if err != nil {
			return nil, err
		}
		m := mail.ResetCode(email, user.Language, code)
		return &m, nil
	}
}

// checkCode compares a code with the one sent to the address, and returns its hash, to be spent with spendCode; nil means
// that it is not right. wait is over zero when there were too many wrong ones.
func (s *Server) checkCode(ctx context.Context, client, purpose, email, typed string) (hash []byte, wait time.Duration, err error) {
	if wait, blocked := s.Limits.WrongCodeIP.Blocked(client); blocked {
		return nil, max(wait, time.Second), nil
	}
	hash, err = s.DB.TryEmailCode(ctx, dbgen.TryEmailCodeParams{Purpose: purpose, Email: email, Now: s.now(), MaxAttempts: emailCodeAttempts})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, fmt.Errorf("look up a code: %w", err)
	}
	if err != nil || !auth.EmailCodeMatches(typed, hash) {
		s.Limits.WrongCodeIP.Fail(client)
		return nil, 0, nil
	}
	return hash, 0, nil
}

// spendCode uses the code up, in the transaction of what it allows. errCodeGone: somebody else did meanwhile.
func spendCode(ctx context.Context, q dbgen.Querier, purpose, email string, hash []byte) error {
	n, err := q.SpendEmailCode(ctx, dbgen.SpendEmailCodeParams{Purpose: purpose, Email: email, CodeHash: hash})
	if err != nil {
		return fmt.Errorf("spend a code: %w", err)
	}
	if n == 0 {
		return errCodeGone
	}
	return nil
}

// GetAuthOptions tells the page how people register here.
func (s *Server) GetAuthOptions(ctx context.Context, _ api.GetAuthOptionsRequestObject) (api.GetAuthOptionsResponseObject, error) {
	open, err := s.registrationOpen(ctx)
	if err != nil {
		return nil, err
	}
	registration := api.Invite
	if open {
		registration = api.Open
	}
	options := api.GetAuthOptions200JSONResponse{Registration: registration, EmailCodes: s.Mail != nil}
	if s.PrivacyURL != "" {
		options.PrivacyUrl = &s.PrivacyURL
	}
	return options, nil
}

// ForgotPassword sends a code to the address if it has an account, and answers the same if it has none.
func (s *Server) ForgotPassword(ctx context.Context, request api.ForgotPasswordRequestObject) (api.ForgotPasswordResponseObject, error) {
	unavailable := api.ForgotPassword503JSONResponse(coded(api.ErrorCodeUnavailable, emailUnavailable))
	if s.Mail == nil {
		return unavailable, nil
	}
	if request.Body == nil {
		return api.ForgotPassword400JSONResponse(coded(api.ErrorCodeInvalidRequest, "expected a JSON body")), nil
	}
	email, err := auth.NormalizeEmail(request.Body.Email)
	if err != nil {
		return api.ForgotPassword400JSONResponse(coded(api.ErrorCodeInvalidEmail, "not a valid email address")), nil
	}
	wait, queued := s.askForCode(clientFrom(ctx), codeReset, email, s.resetLetter(email))
	switch {
	case wait > 0:
		return api.ForgotPassword429JSONResponse{TooManyAttemptsJSONResponse: tooManyAttempts(wait)}, nil
	case !queued:
		return unavailable, nil
	}
	return api.ForgotPassword202Response{}, nil
}

// ResetPassword sets a new password with the code from the email, and ends every session: whoever knew the old password
// is out.
func (s *Server) ResetPassword(ctx context.Context, request api.ResetPasswordRequestObject) (api.ResetPasswordResponseObject, error) {
	body := request.Body
	if body == nil {
		return api.ResetPassword400JSONResponse(coded(api.ErrorCodeInvalidRequest, "expected a JSON body")), nil
	}
	if err := auth.ValidatePassword(body.Password); err != nil {
		return api.ResetPassword400JSONResponse(coded(api.ErrorCodeWeakPassword, err.Error())), nil
	}
	wrongCode := api.ResetPassword400JSONResponse(coded(api.ErrorCodeWrongCode, wrongEmailCode))
	email, err := auth.NormalizeEmail(body.Email)
	if err != nil {
		return wrongCode, nil
	}
	codeHash, wait, err := s.checkCode(ctx, clientFrom(ctx), codeReset, email, body.Code)
	switch {
	case err != nil:
		return nil, err
	case wait > 0:
		return api.ResetPassword429JSONResponse{TooManyAttemptsJSONResponse: tooManyAttempts(wait)}, nil
	case codeHash == nil:
		return wrongCode, nil
	}

	passwordHash, err := s.Hasher.Hash(ctx, body.Password)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}
	var user dbgen.User
	err = s.Tx(ctx, func(q dbgen.Querier) error {
		if err := spendCode(ctx, q, codeReset, email, codeHash); err != nil {
			return err
		}
		var err error
		if user, err = q.GetUserByEmail(ctx, email); errors.Is(err, pgx.ErrNoRows) {
			return errCodeGone // the account was deleted after the code was sent
		} else if err != nil {
			return fmt.Errorf("look up user: %w", err)
		}
		if err := q.SetUserPassword(ctx, dbgen.SetUserPasswordParams{ID: user.ID, PasswordHash: passwordHash}); err != nil {
			return fmt.Errorf("set password: %w", err)
		}
		if err := q.DeleteUserSessions(ctx, user.ID); err != nil {
			return fmt.Errorf("end sessions: %w", err)
		}
		return nil
	})
	if errors.Is(err, errCodeGone) {
		return wrongCode, nil
	}
	if err != nil {
		return nil, err
	}
	s.Limits.LoginEmail.Reset(email) // the failed attempts were at the old password
	s.Logger.Info("password reset by email", "user_id", user.ID)
	return api.ResetPassword204Response{}, nil
}
