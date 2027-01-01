package mail

import "strings"

// The letters, in the two languages of the service. The code is in the text and not in the subject, which a locked phone
// may show to anyone. There are no links: the code is typed into the page that asked for it.

func pick(language, en, ru string) string {
	if language == "ru" {
		return ru
	}
	return en
}

// RegisterCode carries the code that confirms the address of a new account.
func RegisterCode(to, language, code string) Message {
	return Message{To: to,
		Subject: pick(language, "Your PigeonDrop code", "Ваш код PigeonDrop"),
		Text: strings.ReplaceAll(pick(language,
			`Your code to create a PigeonDrop account:

    {code}

Type it into the page where you are registering. It is valid for one hour.

If you are not registering, ignore this email: without the code no account is created.
`,
			`Код для создания аккаунта PigeonDrop:

    {code}

Введите его на странице, где вы регистрируетесь. Код действует один час.

Если вы не регистрировались, ничего делать не нужно: без кода аккаунт не появится.
`), "{code}", code)}
}

// AlreadyRegistered goes to an address that has an account when somebody registers with it: the page must not tell
// strangers who has an account, but the owner of the address may know.
func AlreadyRegistered(to, language string) Message {
	return Message{To: to,
		Subject: pick(language, "You already have a PigeonDrop account", "У вас уже есть аккаунт PigeonDrop"),
		Text: pick(language,
			`Somebody, probably you, tried to create a PigeonDrop account with this address. There already is one.

Sign in with your password. If you do not remember it, press "Forgot your password?" on the sign-in page.

If it was not you, ignore this email: nothing has changed.
`,
			`Кто-то, скорее всего вы, хотел создать аккаунт PigeonDrop с этим адресом. Такой аккаунт уже есть.

Войдите со своим паролем. Если не помните его, нажмите «Забыли пароль?» на странице входа.

Если это были не вы, ничего делать не нужно: ничего не изменилось.
`)}
}

// ResetCode carries the code that allows setting a new password.
func ResetCode(to, language, code string) Message {
	return Message{To: to,
		Subject: pick(language, "Your code for a new password", "Код для нового пароля"),
		Text: strings.ReplaceAll(pick(language,
			`Your code to set a new password in PigeonDrop:

    {code}

Type it into the page where you asked for it. It is valid for one hour.

If you did not ask for a new password, ignore this email and give the code to nobody: your password stays as it is.
`,
			`Код для смены пароля в PigeonDrop:

    {code}

Введите его на странице, где вы его запросили. Код действует один час.

Если вы не меняли пароль, ничего делать не нужно, только никому не сообщайте код: пароль останется прежним.
`), "{code}", code)}
}

// Check is what the operator's command sends.
func Check(to string) Message {
	return Message{To: to, Subject: "PigeonDrop can send email", Text: "This is the test letter of `pigeondrop mail check`. The mail settings work.\n"}
}
