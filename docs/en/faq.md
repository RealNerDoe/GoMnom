# FAQ

Questions from running GoMnom, with short answers and links to the details.

## Sign-in and security

### What happens if I do not set `GOMNOM_TOTP_KEY`?

Two-factor authentication ([ADR 0016](adr/0016-two-factor-authentication.md)) works anyway. The key encrypts the secrets of authenticator apps; without a configured one, GoMnom handles it itself:

1. At startup it looks for a stored key in the database (table `instance_secrets`, name `totp_key`), like the Web Push key.
2. If there is none, it creates a random 32-byte key once, stores it there and logs: `generated a key for TOTP secrets and stored it in the database; set GOMNOM_TOTP_KEY_FILE to keep it apart from backups`.
3. Every later start uses the same key. Restarts, upgrades and restoring a backup do not change it.

The drawback: key and encrypted secrets are in the same database and therefore together in every backup. Whoever gets hold of a backup can decrypt the secrets. Passwords stay protected (Argon2id hashes); but with a person's password, a stolen backup also yields their second factor.

For a home instance with encrypted backups that can be acceptable. Otherwise set your own key from the start, before anyone sets up an app:

```bash
openssl rand -base64 32 > secrets/gomnom_totp_key   # readable by GOMNOM_UID, e.g. chown 1000:1000 and chmod 600
```

and pass it as `GOMNOM_TOTP_KEY_FILE` (see [Secrets](operations.md#secrets) and the [example .env](dotenv.md)). Keep a copy apart from the backups: without the key, all authenticator app setups are useless.

### What happens if I set or change `GOMNOM_TOTP_KEY` later?

From then on GoMnom uses only the configured key and ignores the one in the database. Authenticator apps set up before cannot be decrypted anymore; the log says at startup how many setups are affected (`TOTP setups cannot be decrypted with the current key`).

Those people sign in with a passkey or a recovery code and set up the app again under *Account → Sign-in and security*. Without either, the operator removes the app with `gomnom user reset-2fa --email <e-mail>`, and the person signs in with the password and sets it up anew.

### How do I move the generated key out of the database without new setups?

Take over the generated key as your configured key; all setups stay valid. GoMnom has no command for this, and the image contains neither a shell nor `sqlite3`, so it is done with `sqlite3` on the host, with the container stopped (paths for the Compose setup):

```bash
docker compose stop gomnom
umask 077
sqlite3 volumes/gomnom/gomnom.db "SELECT value FROM instance_secrets WHERE name = 'totp_key';" > secrets/gomnom_totp_key
```

1. Check that the file holds one line of base64, and give it to `GOMNOM_UID` (e.g. `chown 1000:1000`).
2. Mount it as a secret and set `GOMNOM_TOTP_KEY_FILE` (see [Secrets](operations.md#secrets)).
3. Start GoMnom and check the log: there must be no message about TOTP setups that cannot be decrypted. Sign in once with an authenticator app to be sure.
4. Only then remove the key from the database, so new backups no longer contain it:

   ```bash
   docker compose stop gomnom
   sqlite3 volumes/gomnom/gomnom.db "DELETE FROM instance_secrets WHERE name = 'totp_key';"
   docker compose start gomnom
   ```

Backups made before still contain the key. Delete them, or keep them as securely as the key itself.

### Someone lost their authenticator app and has no recovery codes. What now?

With a passkey of the account they can still sign in and remove or replace the app themselves. Otherwise the operator runs `gomnom user reset-2fa --email <e-mail>` (in Compose: `docker compose exec gomnom /gomnom user reset-2fa --email <e-mail>`). The person gets an e-mail, signs in with the password and sets up the app again.
