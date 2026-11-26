(() => {
  if (!window.fetch || !window.AbortController || !window.FormData || !window.URLSearchParams) return;
  const form = document.querySelector("form[data-sending]");
  if (!form) return;

  const mediaType = "application/vnd.pressprout.form+json";
  const controls = form.querySelector("fieldset");
  const submit = form.querySelector('[type="submit"]');
  const standard = form.querySelector("[data-standard]");
  const problem = document.querySelector("[data-problem]");
  const status = document.querySelector("[data-status]");
  const receipt = document.querySelector("[data-receipt]");
  const restart = document.querySelector("[data-restart]");
  const submitLabel = submit.textContent;
  let body;

  function showProblem(message) {
    problem.textContent = message;
    problem.hidden = false;
    problem.focus();
  }

  standard.addEventListener("click", () => {
    controls.disabled = false;
    HTMLFormElement.prototype.submit.call(form);
  });

  form.addEventListener("submit", async (event) => {
    if (submit.disabled) {
      event.preventDefault();
      return;
    }
    if (!body) {
      const fields = new URLSearchParams();
      for (const [name, value] of new FormData(form)) {
        fields.append(name, value.replace(/\r\n|\r|\n/g, "\r\n"));
      }
      body = fields;
    }
    event.preventDefault();
    controls.disabled = true;
    submit.disabled = true;
    standard.hidden = true;
    problem.hidden = true;
    status.hidden = false;
    status.textContent = form.dataset.sending;
    status.focus();

    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 15000);
    try {
      const response = await fetch(form.action, {
        method: "POST", mode: "same-origin", credentials: "same-origin", redirect: "error",
        headers: { Accept: mediaType }, body, signal: controller.signal,
      });
      const result = response.headers.get("Content-Type") === mediaType ? await response.json() : {};
      if (response.ok && /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(result.receipt)) {
        form.hidden = true;
        body = undefined;
        receipt.querySelector("code").textContent = result.receipt;
        receipt.hidden = false;
        receipt.querySelector("[tabindex]").focus();
      } else if ((response.status === 409 && result.restart) || response.status === 404) {
        form.hidden = true;
        body = undefined;
        restart.hidden = false;
        showProblem(result.problem || form.dataset.unavailable);
      } else if ([400, 403, 413, 415, 422, 429].includes(response.status)) {
        controls.disabled = false;
        body = undefined;
        submit.textContent = submitLabel;
        showProblem(result.problem || form.dataset.rejected);
      } else {
        throw new Error("Unconfirmed submission");
      }
    } catch {
      submit.textContent = form.dataset.retry;
      standard.hidden = false;
      showProblem(form.dataset.uncertain);
    } finally {
      clearTimeout(timeout);
      status.hidden = true;
      submit.disabled = false;
    }
  });
})();
