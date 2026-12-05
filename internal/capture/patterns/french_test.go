package patterns_test

import (
	"strings"
	"testing"
)

func TestRedactTheSecretsFrenchProseGives(t *testing.T) {
	password, webhook := "Hunt3r"+"!x2026Zq", "xK9#mP2"+"$vL7qR4"
	key, token := strings.Repeat("Fa4e", 6), "jt_"+strings.Repeat("9fQ2", 6)
	generated := strings.Repeat("a7Kq", 5)
	runRedacts(t, []redacts{
		{
			"a password and what it is for", "le mot de passe de staging est " + password + " et ne doit jamais être commité.",
			"le mot de passe de staging est [redacted password] et ne doit jamais être commité.",
		},
		{"a password after a colon", "mot de passe : " + password, "mot de passe : [redacted password]"},
		{"a password after a no-break space and a colon", "Mot de passe\u00a0: " + password, "Mot de passe\u00a0: [redacted password]"},
		{"a password after a narrow no-break space and a colon", "Mot de passe\u202f: " + password, "Mot de passe\u202f: [redacted password]"},
		{"a password in short", "mdp: " + password, "mdp: [redacted password]"},
		{"a password in short and in capitals", "MDP : " + password, "MDP : [redacted password]"},
		{"a password in capitals after est", "Le MDP est " + password, "Le MDP est [redacted password]"},
		{"a password in one word", "mot-de-passe=" + password, "mot-de-passe=[redacted password]"},
		{"the password of a role", "le mot de passe admin est " + password + ".", "le mot de passe admin est [redacted password]"},
		{
			"the passwords of a server", "les mots de passe du serveur de prod sont " + password,
			"les mots de passe du serveur de prod sont [redacted password]",
		},
		{"a password that was", "le mot de passe était " + password, "le mot de passe était [redacted password]"},
		{"a password that will be", "le mot de passe sera " + password, "le mot de passe sera [redacted password]"},
		{"a password without a link", "mot de passe " + password, "mot de passe [redacted password]"},
		{"a password in short without a link", "réseau Maison, mdp " + password, "réseau Maison, mdp [redacted password]"},
		{"a password of words in guillemets", "le mot de passe est « soleil »", "le mot de passe est « [redacted password] »"},
		{"a password of words after a label", "Mot de passe : soleil", "Mot de passe : [redacted password]"},
		{"a password of words after a short label", "mdp: soleil", "mdp: [redacted password]"},
		{"a secret and its worth", "Le secret du webhook vaut " + webhook + " !", "Le secret du webhook vaut [redacted secret] !"},
		{"the secret of a client", "le secret client est " + password, "le secret client est [redacted secret]"},
		{"the secret of a jwt", "le secret JWT est " + password, "le secret JWT est [redacted secret]"},
		{"the secret of a jwt after a colon", "le secret JWT : " + password, "le secret JWT : [redacted secret]"},
		{"a secret shared", "le secret partagé est " + password, "le secret partagé est [redacted secret]"},
		{"a secret after a no-break space and a colon", "Secret\u00a0: " + password, "Secret\u00a0: [redacted secret]"},
		{"a secret after a narrow no-break space and a colon", "le secret\u202f: " + password, "le secret\u202f: [redacted secret]"},
		{"a key of an api in guillemets", "la clé d'API est « " + key + " »", "la clé d'API est « [redacted key] »"},
		{"a key of an api in quotes", "la clé API de prod : \"" + key + "\"", "la clé API de prod : \"[redacted key]\""},
		{"a secret key after c'est", "La clé secrète, c'est " + password, "La clé secrète, c'est [redacted key]"},
		{"a private key without accents", "cle privee = " + password, "cle privee = [redacted key]"},
		{"a key of encryption", "la clé de chiffrement est " + password, "la clé de chiffrement est [redacted key]"},
		{"a key of signing", "la clé de signature est " + password, "la clé de signature est [redacted key]"},
		{"a master key", "la clé maître est " + password, "la clé maître est [redacted key]"},
		{"a master key without accents", "la cle maitre est " + password, "la cle maitre est [redacted key]"},
		{"a key of a license", "la clé de licence est " + password, "la clé de licence est [redacted key]"},
		{"a key of a client", "la clé client est " + password, "la clé client est [redacted key]"},
		{"a key of authentication", "la clé d'authentification est " + password, "la clé d'authentification est [redacted key]"},
		{"a key that looks generated", "la clé est " + generated, "la clé est [redacted key]"},
		{"a token of access", "le jeton d'accès de prod : " + token, "le jeton d'accès de prod : [redacted token]"},
		{"a token", "Le jeton est " + token + ", pour un an.", "Le jeton est [redacted token], pour un an."},
		{"a token in english", "le token est " + password, "le token est [redacted token]"},
		{"a token in english of staging", "le token de staging : " + password, "le token de staging : [redacted token]"},
		{"a token in english generated", "le token généré est " + password, "le token généré est [redacted token]"},
		{"a password in english", "le password est " + password, "le password est [redacted password]"},
		{"a key of an api in english", "l'API key est " + password, "l'API key est [redacted key]"},
		{"credentials", "identifiants de connexion : admin/" + password, "identifiants de connexion : [redacted credentials]"},
		{"credentials apart", "identifiants de connexion : admin / " + password, "identifiants de connexion : [redacted credentials]"},
		{"credentials in short", "identifiants : admin/" + password, "identifiants : [redacted credentials]"},
		{"a password that holds a parenthesis after a label", "Mot de passe : Xy7(abc)!", "Mot de passe : [redacted password]"},
		{"a password that holds a parenthesis", "le mot de passe est Hunt3r(x2026)", "le mot de passe est [redacted password]"},
		{"a password that holds a parenthesis in short", "mdp: Pa55(word)", "mdp: [redacted password]"},
		{"a password of words to the end of its label", "Mot de passe : correct horse battery staple", "Mot de passe : [redacted password]"},
		{"a password of blanks to the end of its label", "mot de passe : P@ss w0rd 2026", "mot de passe : [redacted password]"},
		{"a label numbered", "1. Mot de passe : soleil", "1. Mot de passe : [redacted password]"},
		{"a label in bold", "**Mot de passe :** soleil", "**Mot de passe :** [redacted password]"},
		{"a token in guillemets", "le token : « " + password + " »", "le token : « [redacted token] »"},
		{"a password in english in guillemets", "le password : « " + password + " »", "le password : « [redacted password] »"},
		{"a secret in guillemets without a link", "le secret « " + password + " »", "le secret « [redacted secret] »"},
		{"a key of an api in english in guillemets", "l'API key « " + password + " »", "l'API key « [redacted key] »"},
		{"a token generated before a colon", "le token généré: " + password, "le token généré: [redacted token]"},
		{"the secret of a client before a colon", "le secret client: " + password, "le secret client: [redacted secret]"},
		{"a label before a value a symbol starts", "Mot de passe : @dmin2024", "Mot de passe : [redacted password]"},
		{"a label before a value a hyphen starts", "mdp: -Hunt3r2026", "mdp: [redacted password]"},
		{"a label before a value a star starts", "mdp: *Pass1word", "mdp: [redacted password]"},
		{"a label before a value an ampersand starts", "mdp: &Secret99", "mdp: [redacted password]"},
		{"guillemets around a value a symbol starts", "le mot de passe est « @dmin2024 »", "le mot de passe est « [redacted password] »"},
		{"quotes around a value a symbol starts", `le mot de passe est "@dmin2024"`, `le mot de passe est "[redacted password]"`},
		{"two labels a slash parts", "mdp root : A1b2!c / mdp user : D3e4!f", "mdp root : [redacted password] / mdp user : [redacted password]"},
		{
			"two passwords a slash parts", "Mot de passe admin : A1b2!c / Mot de passe user : D3e4!f",
			"Mot de passe admin : [redacted password] / Mot de passe user : [redacted password]",
		},
		{"an elided article before a label", "l'API key : " + password + " et la suite du texte", "l'API key : [redacted key] et la suite du texte"},
		{"a secret of english and which", "Secret JWT : " + password, "Secret JWT : [redacted secret]"},
		{"a token of english and which", "Token Stripe : " + password, "Token Stripe : [redacted token]"},
		{"a password of english and which", "Password admin : " + password, "Password admin : [redacted password]"},
		{"a key of english and which", "api key prod : " + password, "api key prod : [redacted key]"},
		{"a token of english after a possessive", "Mon token Stripe : " + password, "Mon token Stripe : [redacted token]"},
		{"a token of english inside a sentence", "Voici mon token Stripe : " + password, "Voici mon token Stripe : [redacted token]"},
		{"a token of english and which in parentheses", "Token (prod) : " + password, "Token (prod) : [redacted token]"},
		{"a secret of english and which before an equals sign", "Secret webhook = " + password, "Secret webhook = [redacted secret]"},
		{"a secret of english and which without a link", "Secret JWT " + password, "Secret JWT [redacted secret]"},
		{"a word of another script", "le mot de passe est Пароль", "le mot de passe est [redacted password]"},
		{"a word in capitals with accents", "le mot de passe est Måneskjørt", "le mot de passe est [redacted password]"},
	})
}

func TestRedactFrenchProseInsideStrings(t *testing.T) {
	password := "Hunt3r" + "!x2026"
	runRedacts(t, []redacts{
		{
			"the content of a write", `{"content":"Mot de passe : ` + password + `","file_path":"notes.md"}`,
			`{"content":"Mot de passe : [redacted password]","file_path":"notes.md"}`,
		},
		{
			"the new string of an edit", `{"new_string":"le mdp est ` + password + `","old_string":"a"}`,
			`{"new_string":"le mdp est [redacted password]","old_string":"a"}`,
		},
		{
			"a message of a commit", `{"command":"git commit -m \"mdp: ` + password + `\""}`,
			`{"command":"git commit -m \"mdp: [redacted password]\""}`,
		},
		{
			"the body of a request", `{"body":"le secret du webhook vaut ` + password + `"}`,
			`{"body":"le secret du webhook vaut [redacted secret]"}`,
		},
		{"a string of the shell", "echo 'le mot de passe est " + password + "'", "echo 'le mot de passe est [redacted password]'"},
		{
			"a label a string starts", `{"msg":"Mot de passe : soleil"}`, `{"msg":"Mot de passe : [redacted password]"}`,
		},
		{
			"a password on a line of a note", `{"content":"# Accès staging\nMot de passe : ` + password + `\n"}`,
			`{"content":"# Accès staging\nMot de passe : [redacted password]\n"}`,
		},
		{"a password in short on a line", `{"content":"x\nmdp: ` + password + `"}`, `{"content":"x\nmdp: [redacted password]"}`},
		{
			"a password in capitals after a tab", `{"content":"x\n\tMDP : ` + password + `"}`,
			`{"content":"x\n\tMDP : [redacted password]"}`,
		},
		{
			"credentials on a line", `{"content":"# Accès\nidentifiants : admin/` + password + `"}`,
			`{"content":"# Accès\nidentifiants : [redacted credentials]"}`,
		},
		{
			"a key of an api on a line", `{"content":"# Accès\nclé API : ` + password + `"}`,
			`{"content":"# Accès\nclé API : [redacted key]"}`,
		},
		{
			"a secret on a line", `{"content":"# Accès\nSecret` + "\u00a0" + `: ` + password + `"}`,
			`{"content":"# Accès\nSecret` + "\u00a0" + `: [redacted secret]"}`,
		},
		{
			"an article and which on a line", `{"content":"x\nle secret client : ` + password + `"}`,
			`{"content":"x\nle secret client : [redacted secret]"}`,
		},
		{"an elided article on a line", `{"content":"x\nl'API key : ` + password + `"}`, `{"content":"x\nl'API key : [redacted key]"}`},
		{
			"an elided article starting a string", `{"content":"l'API key : ` + password + ` puis on relance","x":1}`,
			`{"content":"l'API key : [redacted key] puis on relance","x":1}`,
		},
	})
}

func TestKeepFrenchProseThatGivesNoSecret(t *testing.T) {
	for _, text := range []string{
		"la clé du problème est simple.",
		"le mot de passe est trop court.",
		"le mot de passe est réinitialisé chaque mois.",
		"le mot de passe est soleil",
		"Le mot de passe doit contenir 12 caractères.",
		"le mot de passe est dans le coffre.",
		"le mot de passe est $DB_PASSWORD",
		"mot de passe oublié : cliquez sur le lien.",
		"le secret de la réussite est le travail.",
		"la clé est Abc123",
		"the MDP: 0.9 discount",
		"MDP = (S, A, P, R)",
		"the secret sauce: 2 cups",
		"Tokens : 1500",
		"token count : 42",
		"le jeton est expiré.",
		"mdp = request.form[\"mdp\"]",
		"mdp = os.Getenv(\"MDP\")",
		"mdp = args[1]",
		"const cle = getKey(2)",
		"mdp = hacher(mdp, sel)",
		"jeton = genererJeton(user, 3600)",
		"const jeton = jwt.sign(payload, cle, { expiresIn: 3600 })",
		"mdp = bcrypt.hashpw(mdp, bcrypt.gensalt(12))",
		"mdp = MDP(states, actions)",
		"mdp = GridWorld(4, 4)",
		"mdp = sha256(mdp + sel)",
		"Password Strength : 3",
		"Token Balance : 1500",
		"API Key Rotation : 90",
		"Tokens Remaining : 1500",
		"Password Attempts : 3",
		"tokens used : 1500",
		"API key status : 200",
		"Secret Santa : 2024",
		`fmt.Println("Mot de passe : " + mdp + " (" + n + ")")`,
		`print("mdp: " + mdp + ", user: " + user)`,
		"mdp: $DB_PASSWORD",
		"mdp = process.env.MDP",
		"mdp: z.string().min(8)",
		"mdp: string",
		"mdp = os.environ['MDP']",
		"MDP = (S, A, P, R)",
	} {
		runRedacts(t, []redacts{{text, text, text}})
	}
}

func TestFrenchProseIsQuick(t *testing.T) {
	runQuick(t, []quick{
		{"passwords too short", repeated("le mot de passe de staging est trop court. ")},
		{"passwords given", repeated("mot de passe : Hunt3r!x2026Zq ")},
		{"keys and what they are of without a value", repeated("la clé du problème de la clé de ")},
		{"names alone", repeated("mdp secret jeton clé token password ")},
		{"names before colons", repeated("mdp:$mdp:")},
		{"a name before a long word", "mot de passe " + repeated("a")},
		{"a name before a long value", "mot de passe : $" + repeated("a")},
		{"guillemets left open", repeated("mdp: « mdp: x ")},
		{"guillemets left open after est", repeated("mdp est « mdp est x ")},
		{"guillemets left open without blanks", repeated("mdp:«mdp:x ")},
		{"escaped quotes left open", repeated(`mdp: \"mdp: x `)},
		{"passwords without a link", repeated("mdp Hunt3r!x2026 ")},
		{"credentials apart", repeated("identifiants : a / b / ")},
		{"tokens in english and what they are", repeated("le token généré est trop ")},
		{"keys and what they are for", repeated("la clé de chiffrement de la clé de ")},
		{"secrets after no-break spaces", repeated("Secret\u00a0: Secret\u202f: ")},
		{"calls", repeated("mdp = hacher(")},
		{"names after escaped line breaks", repeated(`\nmdp: x`)},
		{"a label before a long line", "Mot de passe : " + repeated("a ")},
		{"labels numbered in bold", repeated("1. **Mot de passe :** ")},
		{"tokens in guillemets", repeated("le token : « x » ")},
		{"labels strings start", repeated(`print("mdp: " + `)},
		{"names of english in tables", repeated("Password Strength : 3 ")},
		{"labels a slash parts", repeated("mdp root : A1b2!c / ")},
		{"names of english and which", repeated("Token Stripe : x Secret JWT x ")},
		{"articles after escaped line breaks", repeated(`\nle token : x`)},
	})
}
