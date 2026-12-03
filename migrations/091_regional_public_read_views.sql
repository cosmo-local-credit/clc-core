-- Pending Post contact requests remain private until the resource is public.
CREATE OR REPLACE VIEW deliverable_post_contact_requests AS
SELECT r.id, r.author_id
FROM post_contact_requests r
JOIN reports p ON p.id = r.post_id
JOIN users author ON author.id = r.author_id
JOIN users requester ON requester.id = r.requester_id
WHERE r.status = 'pending'
  AND p.status = 'APPROVED' AND p.listing_status = 'approved' AND NOT p.regional_retired
  AND lower(p.author_address) = lower(author.blockchain_address)
  AND author.status = 'APPROVED' AND NOT user_retiring(author.id)
  AND requester.status = 'APPROVED' AND NOT user_retiring(requester.id)
  AND NOT EXISTS (
      SELECT 1 FROM user_blocks b
      WHERE (b.blocker_id = r.requester_id AND b.blocked_id = r.author_id)
         OR (b.blocker_id = r.author_id AND b.blocked_id = r.requester_id)
  );
