-- Preserve every historical job; conflicting active owners must be resolved explicitly.
INSERT INTO background_job_unique_keys (site_id, queue, job_type, unique_key, job_id)
SELECT j.site_id, j.queue, j.job_type, j.unique_key, j.job_id
FROM background_jobs j
WHERE j.unique_key <> '' AND j.state IN ('ready', 'leased')
  AND NOT EXISTS (
    SELECT 1 FROM background_job_unique_keys k
    WHERE k.site_id=j.site_id AND k.queue=j.queue AND k.job_type=j.job_type
      AND k.unique_key=j.unique_key AND k.job_id=j.job_id
  );