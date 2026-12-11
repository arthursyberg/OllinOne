# Sister Apps sign in at the Hub

A User connects a phone by signing in on the Hub's own page, in the phone's browser sheet, with their usual password and two-factor code. The Sister App is a public OpenID Connect client that uses the authorization code flow with PKCE, like any other native app. The QR code the Hub shows only says which Hub and which App it is for, so it is not secret and never runs out, and a User can type the Hub's address instead.

Until now the QR code was itself the sign-in: it held a one-time code, and whoever scanned it within five minutes was signed in as the User who opened the page. That kept the promise of story 84 of issue #5, "I never type a password on my phone". We drop that promise. Keeping it meant that a photo or a glance at the screen was enough to sign in as someone else, with no password and no second factor, and that a User needed a second screen already signed in. Typing a password once on each phone, and again only after signing out, being disconnected, 30 days without use or a move to another domain, is a small price. The Sister App still never sees the password.

The Hub always asks the User before it signs a phone in, even when the phone's browser is already signed in, and the server refuses to approve the sign-in without their agreement. Otherwise any app on the phone could get itself signed in with nobody noticing. The Hub cannot prove which app is asking, only what it claims to be: PKCE stops another app from using a code it intercepts, and the question stops a silent sign-in, but neither stops a User who agrees to a malicious app's request.

## Considered Options

- **A one-time code in the QR code.** We did this, and dropped it, for the reasons above. It also left every App Author to write sign-in against an endpoint of our own instead of using a well-tested OpenID Connect library.
- **Keep the one-time code as a second way to connect.** Rejected: the weaker way would still be there for anyone to use. No published Sister App relies on it.
- **A password form inside the Sister App.** Rejected: every Sister App could then read its Users' Hub passwords.
- **Put the App's address in the QR code too.** Rejected: a forged code could name the real Hub and someone else's server, and the phone would hand that server its access token. The Hub gives the address in the ID token, as `app_url`.
- **Skip the question when the browser is already signed in.** Rejected: it saves one tap and allows a silent sign-in.

## Consequences

- `sisterApp.id` in the App Package now decides where the Hub sends the User back, `<sisterApp.id>:/signed-in`, so it must be a lower-case reverse-domain identifier. An App that changes it breaks sign-in for copies of its Sister App already on phones.
- Signing in on a phone also signs its browser in to the Hub, and signing out of the Sister App leaves that in place.
- Phones connected with a one-time code keep working, because their tokens did not change.
