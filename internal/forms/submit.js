(() => {
  const form = document.querySelector("form[data-sending]");
  if (!form) return;

  // reCAPTCHA loads from Google only after the visitor starts the check. The widget adds its
  // own g-recaptcha-response field to the form, so native submission carries the token too.
  const check = form.querySelector("[data-recaptcha]");
  let widget;
  const token = () => (widget !== undefined && window.grecaptcha ? window.grecaptcha.getResponse(widget) : "");
  const resetCheck = () => {
    if (widget !== undefined && window.grecaptcha) window.grecaptcha.reset(widget);
  };
  if (check) {
    const start = check.querySelector("[data-recaptcha-start]");
    start.addEventListener("click", () => {
      start.disabled = true;
      const slot = document.createElement("div");
      check.append(slot);
      window.pressproutRecaptchaReady = () => {
        widget = window.grecaptcha.render(slot, { sitekey: check.dataset.sitekey });
        start.hidden = true;
      };
      const script = document.createElement("script");
      script.src = "https://www.google.com/recaptcha/api.js?onload=pressproutRecaptchaReady&render=explicit&hl=" +
        encodeURIComponent(check.dataset.hl);
      script.async = true;
      script.onerror = () => {
        slot.remove();
        script.remove();
        start.disabled = false;
      };
      document.head.append(script);
    });
  }

  if (!window.fetch || !window.AbortController || !window.FormData || !window.URLSearchParams) return;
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
    if (check && !token()) {
      event.preventDefault();
      showProblem(check.dataset.missing);
      return;
    }
    if (!body) {
      const fields = new URLSearchParams();
      for (const [name, value] of new FormData(form)) {
        fields.append(name, value.replace(/\r\n|\r|\n/g, "\r\n"));
      }
      body = fields;
    } else if (check) {
      // A retry keeps the same answers and submission ID; only the spent token changes.
      body.set("g-recaptcha-response", token());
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
    let serverProblem = "";
    try {
      const response = await fetch(form.action, {
        method: "POST", mode: "same-origin", credentials: "same-origin", redirect: "error",
        headers: { Accept: mediaType }, body, signal: controller.signal,
      });
      const result = response.headers.get("Content-Type") === mediaType ? await response.json() : {};
      if (result.recaptcha) {
        resetCheck();
        serverProblem = result.problem || "";
      }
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
      // The token may have reached the server; a retry needs a new check.
      if (!serverProblem) resetCheck();
      submit.textContent = form.dataset.retry;
      standard.hidden = false;
      showProblem(serverProblem || form.dataset.uncertain);
    } finally {
      clearTimeout(timeout);
      status.hidden = true;
      submit.disabled = false;
    }
  });
})();
