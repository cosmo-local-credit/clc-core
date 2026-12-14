-- price remains the voucher quantity for existing readers and writers. Keep the
-- issuer's exact unit price separately because division can be non-terminating.
-- Older rows continue to read as price * voucher_value until the first revaluation.
ALTER TABLE offerings ADD COLUMN price_in_unit_of_account NUMERIC
    CONSTRAINT offerings_account_price_positive CHECK (price_in_unit_of_account > 0);

-- Keep at least 36 fractional digits for repeating equivalents, and enough
-- places to retain a small input even when the divisor is large.
CREATE FUNCTION offering_voucher_amount(amount NUMERIC, rate NUMERIC)
RETURNS NUMERIC LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT trim_scale(round(amount, greatest(36, scale(amount) + length(trunc(rate)::TEXT))) / rate)
$$;

-- Voucher profile edits, including edits published after moderation, take
-- effect atomically with their affected Offers. Avoid rewriting unrelated rows.
CREATE FUNCTION revalue_voucher_offerings() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.voucher_uoa IS DISTINCT FROM OLD.voucher_uoa THEN
        -- Keep the voucher quantity. Derive the new unit price from the exact
        -- previous price and rate when possible to avoid a round trip via 1/3.
        UPDATE offerings
        SET price_in_unit_of_account = CASE
            WHEN NEW.voucher_uoa IS NOT NULL AND NEW.voucher_value > 0 AND OLD.voucher_value > 0
            THEN offering_voucher_amount(price_in_unit_of_account * NEW.voucher_value, OLD.voucher_value)
        END
        WHERE voucher_id = NEW.id AND price_in_unit_of_account IS NOT NULL;
    ELSIF OLD.voucher_uoa IS NOT NULL THEN
        -- Capture a legacy price using the previous rate before changing the
        -- quantity. A missing or zero rate cannot price an Offer.
        UPDATE offerings
        SET price_in_unit_of_account = COALESCE(price_in_unit_of_account, price * OLD.voucher_value),
            price = CASE WHEN NEW.voucher_value > 0 THEN offering_voucher_amount(
                COALESCE(price_in_unit_of_account, price * OLD.voucher_value), NEW.voucher_value
            ) ELSE price END
        WHERE voucher_id = NEW.id AND price > 0
          AND (price_in_unit_of_account IS NOT NULL OR OLD.voucher_value > 0);
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER revalue_voucher_offerings
    AFTER UPDATE OF voucher_value, voucher_uoa ON vouchers
    FOR EACH ROW WHEN (OLD.voucher_value IS DISTINCT FROM NEW.voucher_value
                    OR OLD.voucher_uoa IS DISTINCT FROM NEW.voucher_uoa)
    EXECUTE FUNCTION revalue_voucher_offerings();
