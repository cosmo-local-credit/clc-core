-- Keep the current value in vouchers.terms. When an approved or direct edit
-- replaces it, retain exactly what holders could read, including a prior URL
-- or the absence of terms. Do not fetch content from issuer-controlled URLs.
CREATE TABLE voucher_terms_history (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    voucher_id INT NOT NULL REFERENCES vouchers(id) ON DELETE CASCADE,
    terms TEXT,
    replaced_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX voucher_terms_history_voucher_idx ON voucher_terms_history (voucher_id, id);

CREATE FUNCTION archive_voucher_terms() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO voucher_terms_history (voucher_id, terms) VALUES (OLD.id, OLD.terms);
    RETURN NULL;
END;
$$;

CREATE TRIGGER archive_voucher_terms
    AFTER UPDATE OF terms ON vouchers
    FOR EACH ROW WHEN (OLD.terms IS DISTINCT FROM NEW.terms)
    EXECUTE FUNCTION archive_voucher_terms();
