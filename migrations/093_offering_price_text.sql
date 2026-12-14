-- Keep imported and legacy numeric prices intact. The voucher supplies the
-- current unit of account at read time. New clients write a single display line.
ALTER TABLE offerings ADD COLUMN price_text TEXT
    CONSTRAINT offerings_price_text_valid CHECK (
        price_text IS NULL OR (
            char_length(price_text) BETWEEN 1 AND 64 AND btrim(price_text) <> ''
            AND price_text !~ '[[:cntrl:]]'
            AND price_text !~ U&'[\2028\2029]'
        )
    );
