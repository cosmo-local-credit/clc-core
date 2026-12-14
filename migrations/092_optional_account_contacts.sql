-- Contact details are optional and may be shared. Wallets and recipient names
-- remain unique. Old clients used a per-wallet placeholder when email was blank.
ALTER TABLE users
    DROP CONSTRAINT users_at_least_one_contact,
    DROP CONSTRAINT users_email_unique,
    DROP CONSTRAINT users_phone_unique;

UPDATE users SET email = NULL
WHERE lower(email) = 'pending+' || substr(lower(blockchain_address), 3) || '@clc.local';

DROP INDEX IF EXISTS users_recipient_phone_exact_idx;
DROP INDEX IF EXISTS users_email_trgm_idx;
DROP INDEX IF EXISTS users_phone_trgm_idx;
