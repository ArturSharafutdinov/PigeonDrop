package telegram

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ArturSharafutdinov/PigeonDrop/backend/internal/db/dbgen"
)

// The button under every recording in the chat ("Seen", or its Russian equivalent for a Russian-speaking chat).
// Pressing it removes the recording from the chat, so that the chat does not fill up with recordings that were already
// looked at, but not at once: the recording's messages stay for a few seconds (BotSettings.SeenUndo) with an "Undo"
// button in place of "Seen", and are deleted when that time is up. "Undo" in time puts "Seen" back and nothing is
// deleted. It deletes nothing on the server: the recording and its text stay on the page and in the archive.
//
// The pending deletion is a row of the delivery (seen_state, seen_until), not a timer in memory, so a restart of the
// server does not lose it or the chance to take it back. Pressing "Seen" twice schedules it once, pressing "Undo" twice
// cancels it once, and the two never both win: the state is changed by a conditional update, and a deletion that a
// worker has taken is too late for "Undo".
//
// The buttons carry the id of the recording. The bot looks up there which messages of the chat belong to it (a voice
// message with the text as its caption, or a voice message and the text that followed it as a reply). A recording that
// is no longer on the server has no such record, and then nothing can be scheduled: the message the button is under is
// deleted at once, as it is for a message so old (48 hours) that Telegram will not let the bot delete it at all.

const (
	seenPrefix = "seen:"
	undoPrefix = "undo:"

	// Telegram lets a bot delete a message for 48 hours after it was sent; a press under a message that is nearly that
	// old is dealt with at once, because the deletion a few seconds later would be refused.
	deletableFor = 47 * time.Hour
)

// SeenData is what the "Seen" button under the recording id carries back to the bot: 41 bytes, and Telegram allows 64.
func SeenData(id uuid.UUID) string { return seenPrefix + id.String() }

// UndoData is what the "Undo" button carries: the same size.
func UndoData(id uuid.UUID) string { return undoPrefix + id.String() }

func parseButton(data, prefix string) (uuid.UUID, bool) {
	rest, ok := strings.CutPrefix(data, prefix)
	if !ok {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(rest)
	if err != nil || id.String() != rest { // uuid.Parse also takes other spellings; the button only ever carries this one
		return uuid.Nil, false
	}
	return id, true
}

// handleCallback answers a press on a button. Telegram shows the person a progress bar until the press is answered,
// so every path ends in an answer.
func (b *Bot) handleCallback(ctx context.Context, q CallbackQuery) {
	answer := func(text string, alert bool) {
		if err := b.api.AnswerCallbackQuery(ctx, q.ID, text, alert); err != nil && ctx.Err() == nil {
			b.logger.Debug("telegram: could not answer a button press", "error", err)
		}
	}

	seenID, isSeen := parseButton(q.Data, seenPrefix)
	undoID, isUndo := parseButton(q.Data, undoPrefix)
	// Only a press in the person's own chat counts: in a private chat the chat's id is the person's id.
	if !(isSeen || isUndo) || q.From == nil || q.Message == nil || q.Message.Chat.ID != q.From.ID {
		answer("", false)
		return
	}
	if isUndo {
		b.pressUndo(ctx, q, undoID, answer)
		return
	}
	b.pressSeen(ctx, q, seenID, answer)
}

// messagesOf looks up the messages of a recording in the chat and the language of its account. found is false when
// the server has no record of the recording for this chat. A failed lookup is reported as err.
func (b *Bot) messagesOf(ctx context.Context, id uuid.UUID, chat int64, fallback language) (ids []int64, lang language, found bool, err error) {
	lang = fallback
	row, err := b.db.GetTelegramDeliveryMessages(ctx, dbgen.GetTelegramDeliveryMessagesParams{MessageID: id, ChatID: chat})
	switch {
	case err == nil:
		return messageIDs(row.VoiceMessageID, row.TextMessageID), languageOf(row.UserLanguage), true, nil
	case errors.Is(err, pgx.ErrNoRows):
		return nil, lang, false, nil
	default:
		return nil, lang, false, err
	}
}

// messageIDs are the ids that are known, in the order voice message, text.
func messageIDs(voice, text *int64) []int64 {
	var ids []int64
	for _, id := range []*int64{voice, text} {
		if id != nil {
			ids = append(ids, *id)
		}
	}
	return ids
}

// with returns ids with id added when it is not among them.
func with(ids []int64, id int64) []int64 {
	for _, have := range ids {
		if have == id {
			return ids
		}
	}
	return append(ids, id)
}

// setButtons puts the buttons under every message. A message that is gone, or already has them, is not a problem; any
// other failure is only logged: the deletion does not depend on the buttons.
func (b *Bot) setButtons(ctx context.Context, chat int64, ids []int64, buttons []Button) {
	for _, message := range ids {
		err := b.api.SetButtons(ctx, chat, message, buttons)
		if err == nil || ctx.Err() != nil {
			continue
		}
		if kind, isCall := KindOf(err); isCall && kind == Rejected {
			continue // "message is not modified", or the message is not there any more
		}
		b.logger.Warn("telegram: could not change the buttons of a message", "error", err)
	}
}

func (b *Bot) pressSeen(ctx context.Context, q CallbackQuery, id uuid.UUID, answer func(string, bool)) {
	chat, pressed := q.Message.Chat.ID, q.Message.MessageID
	ids, lang, found, err := b.messagesOf(ctx, id, chat, languageOf(q.From.LanguageCode))
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		b.logger.Warn("telegram: could not look up the messages of a recording", "error", err)
		answer(say(lang, phraseTryAgain, b.settings.PageURL), false)
		return
	}
	ids = with(ids, pressed)

	date := time.Unix(q.Message.Date, 0)
	if !found || q.Message.Date == 0 || b.now().Sub(date) > deletableFor {
		// Nothing to schedule (the recording is gone from the server), or too old to be deleted a moment later.
		if !found {
			ids = []int64{pressed}
		}
		b.deleteNow(ctx, chat, pressed, ids, lang, answer)
		return
	}

	row, err := b.db.ScheduleTelegramSeen(ctx, dbgen.ScheduleTelegramSeenParams{MessageID: id, ChatID: chat, DeleteAt: b.now().Add(b.settings.SeenUndo)})
	switch {
	case err == nil:
		ids = with(messageIDs(row.VoiceMessageID, row.TextMessageID), pressed)
		b.setButtons(ctx, chat, ids, []Button{{Text: undoLabel(lang), Data: UndoData(id)}})
	case errors.Is(err, pgx.ErrNoRows):
		// Pressed twice, or pressed again after the deletion was taken or done: nothing more to do.
	default:
		if ctx.Err() != nil {
			return
		}
		b.logger.Warn("telegram: could not schedule the deletion of a recording", "error", err)
		answer(say(lang, phraseTryAgain, b.settings.PageURL), false)
		return
	}
	answer("", false)
}

func (b *Bot) pressUndo(ctx context.Context, q CallbackQuery, id uuid.UUID, answer func(string, bool)) {
	chat, pressed := q.Message.Chat.ID, q.Message.MessageID
	lang := languageOf(q.From.LanguageCode)
	if _, l, found, err := b.messagesOf(ctx, id, chat, lang); err == nil && found {
		lang = l
	}
	row, err := b.db.CancelTelegramSeen(ctx, dbgen.CancelTelegramSeenParams{MessageID: id, ChatID: chat})
	switch {
	case err == nil:
		ids := with(messageIDs(row.VoiceMessageID, row.TextMessageID), pressed)
		b.setButtons(ctx, chat, ids, []Button{{Text: seenLabel(lang), Data: SeenData(id)}})
		answer("", false)
	case errors.Is(err, pgx.ErrNoRows):
		// Nothing is scheduled: either "Undo" was pressed twice (the first press put "Seen" back), or the deletion has
		// been taken already and the messages are going.
		answer(say(lang, phraseUndoTooLate, b.settings.PageURL), false)
	default:
		if ctx.Err() != nil {
			return
		}
		b.logger.Warn("telegram: could not take back the deletion of a recording", "error", err)
		answer(say(lang, phraseTryAgain, b.settings.PageURL), false)
	}
}

// deleteNow deletes the messages from the chat at once, the pressed one last: if that one cannot be deleted, the
// person is told, and the others are already gone.
func (b *Bot) deleteNow(ctx context.Context, chat, pressed int64, ids []int64, lang language, answer func(string, bool)) {
	page := b.settings.PageURL
	order := make([]int64, 0, len(ids))
	for _, message := range ids {
		if message != pressed {
			order = append(order, message)
		}
	}
	order = append(order, pressed)

	pressedStays := false
	for _, message := range order {
		err := b.api.DeleteMessage(ctx, chat, message)
		if err == nil || AlreadyGone(err) {
			continue
		}
		if ctx.Err() != nil {
			return
		}
		if kind, isCall := KindOf(err); isCall && kind == Rejected {
			// Telegram will not delete it: the message is more than 48 hours old.
			pressedStays = pressedStays || message == pressed
			continue
		}
		b.logger.Warn("telegram: could not delete a message from the chat", "error", err)
		answer(say(lang, phraseTryAgain, page), false)
		return
	}

	if pressedStays {
		// A button that offers what cannot be done is worse than none.
		if err := b.api.RemoveButtons(ctx, chat, pressed); err != nil && ctx.Err() == nil {
			b.logger.Debug("telegram: could not remove the button of an old message", "error", err)
		}
		answer(say(lang, phraseTooOld, page), true)
		return
	}
	answer("", false)
}

// RunSeenDeletions deletes the messages of the recordings whose "Seen" was pressed and not taken back, when their time
// is up. It works until ctx ends; run it in a goroutine next to Run.
func (b *Bot) RunSeenDeletions(ctx context.Context) {
	for ctx.Err() == nil {
		processed, err := b.deleteDue(ctx)
		if err != nil {
			if ctx.Err() == nil {
				b.logger.Error("telegram seen deletions", "error", err)
			}
			processed = false // do not spin on an error that repeats
		}
		if processed {
			continue // there may be more waiting
		}
		select {
		case <-ctx.Done():
		case <-time.After(b.settings.SeenPoll):
		}
	}
}

// deleteDue takes the oldest deletion that is due and carries it out. It reports whether there was one. An error means
// the queue itself could not be used (the database); what happens to a deletion, good or bad, is not an error here.
func (b *Bot) deleteDue(ctx context.Context) (bool, error) {
	now := b.now()
	row, err := b.db.ClaimTelegramSeenDeletion(ctx, dbgen.ClaimTelegramSeenDeletionParams{Now: now, LeaseUntil: now.Add(b.settings.SeenLease)})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	log := b.logger.With("message_id", row.MessageID)
	if row.ChatID != nil {
		for _, message := range messageIDs(row.VoiceMessageID, row.TextMessageID) {
			err := b.api.DeleteMessage(ctx, *row.ChatID, message)
			if err == nil || AlreadyGone(err) {
				continue
			}
			if ctx.Err() != nil {
				return true, nil // the lease runs out and the deletion is taken again
			}
			if kind, isCall := KindOf(err); isCall && (kind == Rejected || kind == Blocked) {
				// Trying again cannot help (too old for Telegram, or the chat is gone): take the buttons off if there
				// is still a message to take them from, and let go.
				log.Info("telegram: a message cannot be deleted from the chat", "error", err)
				_ = b.api.RemoveButtons(ctx, *row.ChatID, message)
				continue
			}
			log.Warn("telegram: could not delete a message from the chat, will try again", "error", err)
			return true, nil // seen_until is the lease: the deletion is taken again when it passes
		}
	}
	if err := b.db.FinishTelegramSeenDeletion(ctx, row.MessageID); err != nil {
		return true, err
	}
	log.Debug("telegram: the recording is deleted from the chat")
	return true, nil
}
