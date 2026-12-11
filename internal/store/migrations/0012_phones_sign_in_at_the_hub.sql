-- Phones sign in at the Hub (#75): the QR code only names the Hub and the
-- App, and a Sister App uses the authorization code flow like any App.

-- One-time Pairing codes are gone.
DROP TABLE pairing_codes;

-- A Sister App's sign-in request is stored under its App's id, as its
-- tokens are. device_name, the phone's name, marks it as a phone's; it is
-- NULL for an App's own.
ALTER TABLE oidc_auth_requests ADD COLUMN device_name text;
