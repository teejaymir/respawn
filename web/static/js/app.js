// Minimal behavior that cannot be solved with CSS: toast messages,
// burger menu on narrow screens, Markdown editor (toolbar, image upload),
// sorting via drag & drop (gallery, articles, team, tournament seeding list), keyboard navigation in the image view, copy buttons
// the installable app (service worker, install button, reload button), push messages (adding a device)
// and keeping the scroll position of marked elements across HTMX swaps (data-keep-scroll).
(() => {
  "use strict";

  // ---------- Only HTML gets into the page ----------
  //
  // htmx inserts any successful answer, whatever its type is. A template of a theme could point hx-get
  // at a file under /theme/assets/ and so bring in markup the check of the theme templates never saw.
  // Every answer the app means for the page is text/html, so everything else is refused.
  //
  // This section stays the first one: a theme may write an element that makes the code below fail
  // (id="client-messages", or a name that hides a method of document), and htmx would go on without it.

  // isForeignContent reports whether an answer has a type other than HTML. An empty answer has none and
  // passes: it only carries headers (HX-Redirect, HX-Trigger).
  function isForeignContent(contentType) {
    return Boolean(contentType) && !/^text\/html\s*(;|$)/i.test(contentType.trim());
  }

  // The request is aborted as soon as its headers are there. htmx:beforeSwap would be the obvious place, but
  // htmx sends it to the target: it never reaches the document if that was replaced in the meantime, while
  // parts marked with hx-swap-oob are still inserted. Error answers are not inserted and carry the plain
  // text for the message, so they are left alone.
  document.addEventListener("htmx:beforeRequest", (event) => {
    const request = event.detail.xhr;
    request.addEventListener("readystatechange", () => {
      if (request.readyState !== XMLHttpRequest.HEADERS_RECEIVED || request.status >= 400) return;
      if (!isForeignContent(request.getResponseHeader("Content-Type"))) return;
      request.abort();
      showToast("error", clientMessage("unexpected_answer"));
    });
  }, true);

  // Going back to an address htmx has set (search and pages of a list): htmx keeps no copies of pages
  // (historyCacheSize 0 in base.html), so this always applies. It would load and insert the page without
  // any event to check the answer. The browser loads it as a page of its own instead
  // (replace and not reload(), which would ask to send the form again on a page that answered a POST).
  document.addEventListener("htmx:historyCacheMiss", (event) => {
    event.preventDefault();
    location.replace(location.pathname + location.search);
  });

  // ---------- Toasts ----------

  // clientMessage returns a UI text from the JSON block #client-messages (written by
  // the template, so German text lives only in templates) and replaces
  // placeholders like {name} by the given values.
  const clientMessages = JSON.parse(document.getElementById("client-messages")?.textContent || "{}");
  function clientMessage(key, values = {}) {
    const template = clientMessages[key] ?? key;
    return template.replace(/\{(\w+)\}/g, (match, name) => (name in values ? String(values[name]) : match));
  }

  // The text for the CSS ::after of a running upload comes from the template, too.
  document.documentElement.style.setProperty("--upload-pending-text", JSON.stringify(clientMessage("upload_pending")));

  // showToast shows a message at the bottom right; appearance and fading out are controlled by CSS (.toast).
  // kind: "success" | "error" | "info". Returns the message's element.
  function showToast(kind, message) {
    const toastContainer = document.getElementById("toasts");
    if (!toastContainer || !message) return null;
    const toastElement = document.createElement("div");
    toastElement.className = `toast toast--${kind || "info"}`;
    toastElement.setAttribute("role", kind === "error" ? "alert" : "status");
    toastElement.textContent = message;
    toastContainer.append(toastElement);
    return toastElement;
  }

  // Server: HX-Trigger: {"toast": {"kind": "success", "message": "…"}}
  document.addEventListener("toast", (event) => showToast(event.detail.kind, event.detail.message));

  // Error responses to HTMX requests contain a plain-text message.
  document.addEventListener("htmx:responseError", (event) => {
    const request = event.detail.xhr;
    const isPlainText = (request.getResponseHeader("Content-Type") || "").startsWith("text/plain");
    const message = isPlainText ? request.responseText.trim() : "";
    showToast("error", message || clientMessage("http_error", { status: request.status }));
  });

  document.addEventListener("htmx:sendError", () => showToast("error", clientMessage("server_unreachable")));

  // Remove toasts as soon as their fade-out animation (CSS) has finished.
  document.addEventListener("animationend", (event) => {
    if (event.animationName === "toast-out") event.target.remove();
  });

  // ---------- Burger menu (narrow screens) ----------

  // The button .nav-toggle opens and closes the main menu. The state is held by
  // aria-expanded (for screen readers); the CSS then shows the menu.
  // Esc closes the menu and moves the focus back to the button.
  const menuButton = document.querySelector(".nav-toggle");
  if (menuButton) {
    const isMenuOpen = () => menuButton.getAttribute("aria-expanded") === "true";
    const setMenuOpen = (isOpen) => menuButton.setAttribute("aria-expanded", String(isOpen));
    menuButton.addEventListener("click", () => setMenuOpen(!isMenuOpen()));
    document.addEventListener("keydown", (event) => {
      if (event.key === "Escape" && isMenuOpen()) {
        // Only close the menu – do not additionally trigger the Esc key of the
        // image view (back to the album, registered further below).
        event.stopImmediatePropagation();
        setMenuOpen(false);
        menuButton.focus();
      }
    });
  }

  // ---------- Markdown editor ----------

  // Commands of the editor toolbar (data-markdown-action="…"):
  // wrap   = wrap the selection (e.g. **bold**), clicking again removes it
  // prefix = put a prefix on every selected line (heading, list, quote)
  // The names h2, h3, ul, ol, hr match the HTML elements that are created.
  const TOOLBAR_COMMANDS = {
    bold: { wrap: "**", placeholder: clientMessage("editor_bold_placeholder") },
    italic: { wrap: "_", placeholder: clientMessage("editor_italic_placeholder") },
    strike: { wrap: "~~", placeholder: clientMessage("editor_strike_placeholder") },
    code: { wrap: "`", placeholder: "code" },
    h2: { prefix: "## " },
    h3: { prefix: "### " },
    ul: { prefix: "- " },
    ol: { prefix: "1. " },
    quote: { prefix: "> " },
    link: { isLink: true },
    hr: { insert: "\n\n---\n\n" },
  };

  // replaceRange replaces a text range so that Ctrl+Z keeps working
  // (execCommand ends up in the browser's undo history, setRangeText does not).
  function replaceRange(textarea, start, end, text) {
    textarea.focus();
    textarea.setSelectionRange(start, end);
    if (!document.execCommand("insertText", false, text)) {
      textarea.setRangeText(text, start, end, "end");
    }
  }

  // toggleWrap wraps the selection with marker; without a selection a
  // placeholder text is inserted and selected. If the selection is already wrapped,
  // the marker is removed.
  function toggleWrap(textarea, marker, placeholder) {
    const { selectionStart, selectionEnd, value } = textarea;
    const markerLength = marker.length;
    const isWrapped =
      value.slice(selectionStart - markerLength, selectionStart) === marker &&
      value.slice(selectionEnd, selectionEnd + markerLength) === marker;
    if (isWrapped) {
      replaceRange(textarea, selectionStart - markerLength, selectionEnd + markerLength, value.slice(selectionStart, selectionEnd));
      textarea.setSelectionRange(selectionStart - markerLength, selectionEnd - markerLength);
      return;
    }
    const text = value.slice(selectionStart, selectionEnd) || placeholder;
    replaceRange(textarea, selectionStart, selectionEnd, marker + text + marker);
    textarea.setSelectionRange(selectionStart + markerLength, selectionStart + markerLength + text.length);
  }

  // togglePrefix puts prefix in front of all lines of the selection, or removes it when all
  // lines already have it. For headings an existing level is replaced (## → ###).
  function togglePrefix(textarea, prefix) {
    const { selectionStart, selectionEnd, value } = textarea;
    const blockStart = value.lastIndexOf("\n", selectionStart - 1) + 1;
    let blockEnd = value.indexOf("\n", selectionEnd);
    if (blockEnd === -1) blockEnd = value.length;

    const lines = value.slice(blockStart, blockEnd).split("\n");
    const isRemoving = lines.every((line) => line.startsWith(prefix));
    const newText = lines
      .map((line) => {
        if (isRemoving) return line.slice(prefix.length);
        if (prefix.startsWith("#")) line = line.replace(/^#{1,6}\s*/, ""); // change the level
        return prefix + line;
      })
      .join("\n");

    replaceRange(textarea, blockStart, blockEnd, newText);
    textarea.setSelectionRange(blockStart, blockStart + newText.length);
  }

  // insertLink inserts [Text](https://) and selects the URL, so that it can be overwritten directly.
  function insertLink(textarea) {
    const { selectionStart, selectionEnd, value } = textarea;
    const label = value.slice(selectionStart, selectionEnd) || clientMessage("editor_link_placeholder");
    replaceRange(textarea, selectionStart, selectionEnd, `[${label}](https://)`);
    const urlStart = selectionStart + label.length + 3; // after "[", text and "]("
    textarea.setSelectionRange(urlStart, urlStart + "https://".length);
  }

  // applyCommand runs a toolbar command and then triggers the live preview.
  function applyCommand(textarea, commandName) {
    const command = TOOLBAR_COMMANDS[commandName];
    if (!command) return;
    if (command.wrap) toggleWrap(textarea, command.wrap, command.placeholder);
    else if (command.prefix) togglePrefix(textarea, command.prefix);
    else if (command.isLink) insertLink(textarea);
    else if (command.insert) replaceRange(textarea, textarea.selectionStart, textarea.selectionEnd, command.insert);
    // update the preview (HTMX listens for "input")
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
  }

  // Clicks on toolbar buttons (via event delegation, also works after HTMX swaps).
  // The image button only opens the hidden file dialog.
  document.addEventListener("click", (event) => {
    const button = event.target.closest("[data-markdown-action]");
    const editor = button?.closest("[data-markdown-editor]");
    const textarea = editor?.querySelector("textarea");
    if (!textarea) return;
    event.preventDefault();
    if (button.dataset.markdownAction === "image") {
      editor.querySelector("[data-markdown-upload]")?.click();
      return;
    }
    applyCommand(textarea, button.dataset.markdownAction);
  });

  // Keyboard shortcuts in the editor: Ctrl+B bold, Ctrl+I italic, Ctrl+K link
  document.addEventListener("keydown", (event) => {
    if (!(event.ctrlKey || event.metaKey) || !event.target.matches("[data-markdown-editor] textarea")) return;
    const commandName = { b: "bold", i: "italic", k: "link" }[event.key.toLowerCase()];
    if (commandName) {
      event.preventDefault();
      applyCommand(event.target, commandName);
    }
  });

  // ---------- Upload images (button, drag & drop, paste) ----------

  let uploadCounter = 0;

  // uploadImage uploads a file; a placeholder stays at the cursor position meanwhile.
  async function uploadImage(editor, file) {
    const textarea = editor.querySelector("textarea");
    if (!file.type.startsWith("image/")) return;
    // Limit from the server (web.MaxUploadBytes), rendered into data-max-upload-bytes
    if (file.size > Number(editor.dataset.maxUploadBytes)) {
      showToast("error", clientMessage("file_too_large", { name: file.name }));
      return;
    }

    // placeholder with a running number – several uploads run in parallel
    const placeholder = `![${clientMessage("upload_placeholder", { number: ++uploadCounter })}]()`;
    const cursorPosition = textarea.selectionEnd;
    const separator = cursorPosition > 0 && textarea.value[cursorPosition - 1] !== "\n" ? "\n\n" : "";
    replaceRange(textarea, cursorPosition, cursorPosition, `${separator}${placeholder}\n\n`);

    // The placeholder may meanwhile be somewhere else (text was typed on) – so search
    const replacePlaceholder = (text) => {
      const placeholderStart = textarea.value.indexOf(placeholder);
      if (placeholderStart === -1) return;
      replaceRange(textarea, placeholderStart, placeholderStart + placeholder.length, text);
      textarea.dispatchEvent(new Event("input", { bubbles: true }));
    };

    let response;
    try {
      const formData = new FormData();
      formData.append("file", file);
      response = await fetch(editor.dataset.uploadUrl, { method: "POST", body: formData });
    } catch {
      // fetch only rejects when no answer arrived at all (network, server down)
      replacePlaceholder("");
      showToast("error", clientMessage("server_unreachable"));
      return;
    }
    if (isLoginAnswer(response)) {
      replacePlaceholder("");
      showEditorSessionExpired();
      return;
    }
    const failureMessage = await describeUploadFailure(response);
    if (failureMessage) {
      replacePlaceholder("");
      showToast("error", failureMessage);
      return;
    }
    try {
      replacePlaceholder((await response.json()).markdown);
    } catch {
      replacePlaceholder("");
      showToast("error", clientMessage("upload_failed"));
    }
  }

  // isLoginAnswer reports whether an upload failed because the session has expired: fetch follows the
  // redirect to the login page, so it shows up as a redirected response (200 with HTML).
  function isLoginAnswer(response) {
    return response.redirected || response.status === 401;
  }

  // describeUploadFailure returns the message for a failed upload response, or "" when the
  // response is the expected JSON. Only plain text from the editor branch of the server is shown
  // as it is; HTML error pages (403 from the guard, 413 from the size limit, 500) would otherwise
  // appear as source code in the toast. A missing JSON type counts as a failure, too.
  async function describeUploadFailure(response) {
    const contentType = response.headers.get("Content-Type") || "";
    if (response.ok) return contentType.startsWith("application/json") ? "" : clientMessage("upload_failed");
    if (contentType.startsWith("text/plain")) {
      const serverMessage = (await response.text()).trim();
      if (serverMessage) return serverMessage;
    }
    if (response.status === 403) return clientMessage("upload_forbidden");
    if (response.status === 413) return clientMessage("upload_too_large");
    return clientMessage("http_error", { status: response.status });
  }

  // uploadImages uploads several files in parallel – only if the editor has an
  // upload target (permission media.upload).
  function uploadImages(editor, files) {
    if (!editor.dataset.uploadUrl) return;
    for (const file of files) uploadImage(editor, file);
  }

  // File selection via the image button
  document.addEventListener("change", (event) => {
    if (!event.target.matches("[data-markdown-upload]")) return;
    uploadImages(event.target.closest("[data-markdown-editor]"), event.target.files);
    event.target.value = "";
  });

  // Paste from the clipboard (e.g. screenshot) – text is still pasted normally
  document.addEventListener("paste", (event) => {
    const editor = event.target.closest?.("[data-markdown-editor][data-upload-url]");
    const imageFiles = [...(event.clipboardData?.files || [])].filter((file) => file.type.startsWith("image/"));
    if (!editor || imageFiles.length === 0) return;
    event.preventDefault();
    uploadImages(editor, imageFiles);
  });

  // Drag & drop: .is-dragover marks the target area (styling via CSS)
  document.addEventListener("dragover", (event) => {
    const editor = event.target.closest?.("[data-markdown-editor][data-upload-url]");
    if (!editor || !event.dataTransfer?.types.includes("Files")) return;
    event.preventDefault();
    editor.classList.add("is-dragover");
  });

  // remove the marking when the file leaves the editor field again
  document.addEventListener("dragleave", (event) => {
    const editor = event.target.closest?.("[data-markdown-editor]");
    if (editor && !editor.contains(event.relatedTarget)) editor.classList.remove("is-dragover");
  });

  // file was dropped on the editor
  document.addEventListener("drop", (event) => {
    const editor = event.target.closest?.("[data-markdown-editor][data-upload-url]");
    if (!editor || !event.dataTransfer?.files.length) return;
    event.preventDefault();
    editor.classList.remove("is-dragover");
    // Setting the cursor to the drop position is not reliable in textareas – so at the end of the selection.
    editor.querySelector("textarea").focus();
    uploadImages(editor, event.dataTransfer.files);
  });

  // ---------- Markdown editor: unsaved changes ----------
  //
  // Pages of logged-in users are never stored ("no-store"), so "back" does not bring an unsaved text back.
  // The pages with a Markdown editor (news, article, circular mail, sponsor, tournament template) therefore
  // ask before they are left. A change is unsaved when any field of the form, not only the text, differs from
  // what the server delivered or accepted last. The listeners exist only on these pages.

  // findEditorForm returns the form around the Markdown editor; a page has at most one.
  const findEditorForm = () => document.querySelector("[data-markdown-editor]")?.closest("form") ?? null;

  // readFormFields returns the values of all fields of a form as one comparable text.
  const readFormFields = (form) => new URLSearchParams(new FormData(form)).toString();

  // showEditorSessionExpired says that the text is still there and how to save it. While somebody types on,
  // every preview is refused: as long as one message is visible, no second one appears.
  let sessionExpiredToast = null;
  function showEditorSessionExpired() {
    if (sessionExpiredToast?.isConnected) return;
    sessionExpiredToast = showToast("error", clientMessage("editor_session_expired"));
  }

  // lockWhileSaving makes the form inert until its request has ended: the answer replaces the form or leads to
  // the next page, so whatever was typed meanwhile would be lost. The fields have been read before, and inert does
  // not leave any out. After success with a redirect the form stays locked, like its button; the next page comes.
  function lockWhileSaving(form, request) {
    // An inert form loses the focus: remember who had it, and where the cursor was
    const focusedField = form.contains(document.activeElement) ? document.activeElement : null;
    const { selectionStart, selectionEnd } = focusedField ?? {};
    form.inert = true;

    // "loadend" comes last after every end: any status, no connection, cancelled, or an error in htmx
    request.addEventListener("loadend", () => {
      if (request.status < 400 && request.getResponseHeader("HX-Redirect")) return;
      form.inert = false;

      // The answer may have replaced the form; then its field with the same ID takes the place
      if (!focusedField || document.activeElement !== document.body) return;
      const field = focusedField.isConnected ? focusedField : document.getElementById(focusedField.id);
      field?.focus({ preventScroll: true });
      if (typeof selectionStart === "number") field?.setSelectionRange(selectionStart, selectionEnd);
    });
  }

  // watchEditorForm sets up the question for the editor of the page.
  function watchEditorForm() {
    let editorForm = null;
    let savedFields = null; // null = the server has refused what the form shows

    // rememberDelivered takes a form from the server as the saved state. With an error at a field the server
    // sent back what was typed, without saving it.
    const rememberDelivered = () => {
      editorForm = findEditorForm();
      savedFields = !editorForm || editorForm.querySelector(".field__error") ? null : readFormFields(editorForm);
    };
    rememberDelivered();

    // Saving replaces the whole form (hx-swap="outerHTML"); a swap elsewhere (preview, versions) does not.
    document.addEventListener("htmx:afterSwap", () => {
      if (findEditorForm() !== editorForm) rememberDelivered();
    });

    // Only the form itself: preview, versions and image upload are requests of other elements.
    document.addEventListener("htmx:beforeSend", (event) => {
      if (event.detail.elt === editorForm) lockWhileSaving(editorForm, event.detail.xhr);
    });

    // rememberSent takes the fields as they are for saved, so that leaving does not ask.
    const rememberSent = () => {
      if (editorForm) savedFields = readFormFields(editorForm);
    };

    // This event comes before htmx follows HX-Redirect. The lock of the button says nothing about success:
    // htmx keeps it with every redirect, also with the one to the login.
    document.addEventListener("htmx:beforeOnLoad", (event) => {
      const { xhr: request, requestConfig } = event.detail;
      const redirectTarget = request.getResponseHeader("HX-Redirect");
      if (!redirectTarget) return;

      // The session has expired. htmx would open the login, even in the middle of typing (the preview is a
      // request as well). Prevented, the text stays and htmx unlocks the button: after a login in another tab
      // saving works again.
      if (request.status === 401 && redirectTarget.startsWith("/login")) {
        event.preventDefault();
        showEditorSessionExpired();
        return;
      }

      // Saved, or deleted (which has asked already): the server leads to the next page.
      const hasEndedEditing = requestConfig.elt === editorForm || requestConfig.verb === "delete";
      if (request.status < 400 && hasEndedEditing) rememberSent();
    });

    // Without htmx the browser sends the form itself; htmx prevents that in its own listener on the form.
    document.addEventListener("submit", (event) => {
      if (event.target === editorForm && !event.defaultPrevented) rememberSent();
    });

    window.addEventListener("beforeunload", (event) => {
      if (!editorForm || readFormFields(editorForm) === savedFields) return;
      event.preventDefault();
      event.returnValue = ""; // older browsers need a value
    });
  }
  if (findEditorForm()) watchEditorForm();

  // ---------- Sorting via drag & drop (gallery management, articles, team, tournament seeding list) ----------
  //
  // List: [data-sortable][data-sort-url][data-sort-target], entries: [data-sort-id]; a list whose
  // entries stand below each other (table rows) adds data-sort-axis="vertical". Dragging happens
  // on the element with draggable="true" (preview image, handle) – not on the whole entry, so that
  // one can click into the caption and select text. After dropping, the new order is saved and
  // the element named by data-sort-target is replaced by the server's answer (the newly rendered
  // list). A cancelled drag (Esc, dropped outside the list) and an unchanged order save nothing;
  // when saving fails, the previous order comes back, so the page never shows an order the
  // server does not have.

  let draggedItem = null;
  let orderBeforeDrag = []; // all children of the list in their order at dragstart

  // sortIDsOf returns the IDs of the entries of a list in their current order.
  function sortIDsOf(listElement) {
    return [...listElement.querySelectorAll("[data-sort-id]")].map((item) => item.dataset.sortId);
  }

  document.addEventListener("dragstart", (event) => {
    const item = event.target.closest?.("[data-sortable] [data-sort-id]");
    // Only the element with draggable="true" sorts: links and images in the entry are draggable
    // by nature (in a clickable table row the link covers the whole row)
    if (!item || !event.target.closest('[draggable="true"]')) return;
    draggedItem = item;
    orderBeforeDrag = [...item.parentElement.children];
    item.classList.add("is-dragging");
    event.dataTransfer.effectAllowed = "move";
    event.dataTransfer.setData("text/plain", item.dataset.sortId); // otherwise Firefox does not start the drag
  });

  document.addEventListener("dragover", (event) => {
    if (!draggedItem) return;
    // Dropping is allowed anywhere inside the own list (also on the dragged entry itself, which
    // sits under the pointer after moving); outside of it the drop counts as cancelled.
    if (event.target.closest?.("[data-sortable]") !== draggedItem.closest("[data-sortable]")) return;
    event.preventDefault();
    const targetItem = event.target.closest("[data-sort-id]");
    if (!targetItem || targetItem === draggedItem || targetItem.parentElement !== draggedItem.parentElement) return;
    // Grid (gallery): right half of the target → insert after it, left half → before it.
    // Vertical list (data-sort-axis="vertical", articles): lower half → after, upper half → before.
    const targetBounds = targetItem.getBoundingClientRect();
    const isVertical = targetItem.closest("[data-sortable]").dataset.sortAxis === "vertical";
    const isAfterTarget = isVertical
      ? event.clientY > targetBounds.top + targetBounds.height / 2
      : event.clientX > targetBounds.left + targetBounds.width / 2;
    targetItem.parentElement.insertBefore(draggedItem, isAfterTarget ? targetItem.nextSibling : targetItem);
  });

  document.addEventListener("drop", (event) => {
    if (draggedItem) event.preventDefault();
  });

  document.addEventListener("dragend", async (event) => {
    if (!draggedItem) return;
    const sortableList = draggedItem.closest("[data-sortable]");
    const itemParent = draggedItem.parentElement;
    const previousOrder = orderBeforeDrag;
    const restorePreviousOrder = () => itemParent.append(...previousOrder);
    draggedItem.classList.remove("is-dragging");
    draggedItem = null;
    orderBeforeDrag = [];

    // 1. Cancelled (Esc or dropped outside the list): undo the moves made while dragging
    if (event.dataTransfer?.dropEffect === "none") {
      restorePreviousOrder();
      return;
    }
    // 2. Nothing changed: nothing to save
    const previousIDs = previousOrder.filter((element) => element.matches("[data-sort-id]")).map((item) => item.dataset.sortId);
    if (sortIDsOf(sortableList).join(",") === previousIDs.join(",")) return;

    // 3. Save. URL-encoded like a normal form – FormData would send multipart,
    //    and r.ParseForm on the server does not evaluate that.
    const orderData = new URLSearchParams();
    sortIDsOf(sortableList).forEach((sortID) => orderData.append("order", sortID));
    let response;
    try {
      response = await fetch(sortableList.dataset.sortUrl, { method: "POST", body: orderData });
    } catch {
      response = null; // no answer at all (network)
    }
    if (!response?.ok || response.redirected || isForeignContent(response.headers.get("Content-Type"))) {
      restorePreviousOrder();
      showToast("error", clientMessage("order_save_failed"));
      return;
    }
    // 4. The response is the newly rendered list (positions, arrow buttons) – insert it and let
    //    HTMX process the new elements. After outerHTML the old element is gone, so look up the
    //    new one again.
    const targetSelector = sortableList.dataset.sortTarget;
    document.querySelector(targetSelector).outerHTML = await response.text();
    htmx.process(document.querySelector(targetSelector));
    showToast("success", clientMessage("order_saved"));
  });

  // ---------- Keep the scroll position across swaps ----------
  //
  // A fragment that replaces itself via outerHTML (attendance grid, seat map) is a brand-new
  // element, so its scrollLeft/scrollTop start at 0 and the user is thrown back to the left edge
  // after every click. Elements marked with data-keep-scroll AND a stable id get their position
  // remembered before the swap and restored on the new element with the same id afterwards.
  // htmx:afterSwap fires right after the new content is inserted and before the browser paints
  // (settling only adds/removes classes later), so the restore causes no visible jump.
  const keptScrollPositions = new Map();

  // Remember the scroll position of every marked element inside the swap target (or the target itself).
  document.body.addEventListener("htmx:beforeSwap", (event) => {
    // 1. An aborted swap (error response without swapping) keeps the old DOM, nothing to restore.
    keptScrollPositions.clear();
    if (!event.detail.shouldSwap) {
      return;
    }
    // 2. Collect the marked elements with an id.
    const target = event.detail.target;
    if (!target) {
      return;
    }
    const markedElements = [...target.querySelectorAll("[data-keep-scroll][id]")];
    if (target.matches("[data-keep-scroll][id]")) {
      markedElements.push(target);
    }
    for (const markedElement of markedElements) {
      keptScrollPositions.set(markedElement.id, {
        left: markedElement.scrollLeft,
        top: markedElement.scrollTop,
      });
    }
  });

  // Put the remembered positions onto the new elements with the same id, then forget them.
  document.body.addEventListener("htmx:afterSwap", () => {
    for (const [elementID, position] of keptScrollPositions) {
      const newElement = document.getElementById(elementID);
      if (!newElement) {
        continue;
      }
      // Reading scrollWidth forces layout so the element is scrollable before the values are set.
      void newElement.scrollWidth;
      newElement.scrollLeft = position.left;
      newElement.scrollTop = position.top;
    }
    keptScrollPositions.clear();
  });

  // ---------- Forms and fields without inline handlers ----------
  //
  // The CSP forbids inline JavaScript (hx-on and onfocus need eval/inline code),
  // so these behaviors live here.

  // After an upload the dropzone form is emptied so the same files can be chosen again.
  document.body.addEventListener("htmx:afterRequest", (event) => {
    const requestElement = event.detail.elt;
    if (requestElement instanceof HTMLFormElement && requestElement.matches("form.dropzone")) {
      requestElement.reset();
    }
  });

  // Read-only fields marked with data-select-on-focus select their content on focus (copy & paste).
  document.addEventListener("focusin", (event) => {
    if (event.target.matches?.("input[data-select-on-focus]")) event.target.select();
  });

  // Buttons with data-copy-target="<input id>" copy that field's value. The Clipboard API
  // only exists in secure contexts (HTTPS or localhost) – Respawn often runs on plain HTTP
  // in the LAN, so without it (or when the browser refuses) the text is selected and the
  // toast asks for Ctrl+C. Delegated on document, so buttons swapped in by HTMX work too.
  document.addEventListener("click", (event) => {
    const copyButton = event.target.closest?.("[data-copy-target]");
    const sourceField = copyButton && document.getElementById(copyButton.dataset.copyTarget);
    if (!sourceField) return;
    const selectForManualCopy = () => {
      sourceField.classList.remove("visually-hidden"); // the recovery codes: nobody can copy by hand what they cannot see
      sourceField.focus();
      sourceField.select();
      showToast("info", clientMessage("copy_selected"));
    };
    if (!navigator.clipboard?.writeText) {
      selectForManualCopy();
      return;
    }
    navigator.clipboard.writeText(sourceField.value).then(
      () => showToast("success", clientMessage("copied")),
      selectForManualCopy,
    );
  });

  // ---------- Installable app ----------
  //
  // The service worker (web/static/js/service-worker.js, served at /sw.js) shows an offline page when
  // the server cannot be reached. Browsers register it only on secure connections (HTTPS or
  // localhost); on plain HTTP, as in many LANs, nothing happens and the site works as before.
  // updateViaCache "none": the browser asks the server for a new worker file every time instead of
  // trusting an old copy.

  if ("serviceWorker" in navigator && window.isSecureContext) {
    navigator.serviceWorker.register("/sw.js", { scope: "/", updateViaCache: "none" }).catch(() => {
      // no service worker: the site works as before, only without the offline page
    });
  }

  // Chrome and Edge offer "install" through the beforeinstallprompt event. It is kept until the
  // button [data-install-app] (page "Meine LAN") is clicked; the class can-install-app on <html> makes
  // the CSS show the button. On pages without the button the event is left alone, so the browser may
  // show its own offer there.
  let installPromptEvent = null;
  window.addEventListener("beforeinstallprompt", (event) => {
    if (!document.querySelector("[data-install-app]")) return;
    event.preventDefault();
    installPromptEvent = event;
    document.documentElement.classList.add("can-install-app");
  });

  window.addEventListener("appinstalled", () => {
    installPromptEvent = null;
    document.documentElement.classList.remove("can-install-app");
  });

  document.addEventListener("click", (event) => {
    if (!installPromptEvent || !event.target.closest?.("[data-install-app]")) return;
    const promptEvent = installPromptEvent;
    installPromptEvent = null; // a prompt can only be used once
    promptEvent.prompt();
    promptEvent.userChoice.finally(() => document.documentElement.classList.remove("can-install-app"));
  });

  // ---------- Reload button (installed app) ----------
  //
  // The button [data-reload-page] in the header (only shown in the installed app, CSS) loads the
  // current page again. Always as a GET of the current address: location.reload() would ask to send
  // the form again on a page that answered a POST (field errors, 422). The fragment (#…) is left
  // out, because replacing the address with one that only differs there would jump instead of load.
  // Like the browser's own reload, the page should stay where it was: the position travels through
  // sessionStorage, which may throw (private window, blocked site data) – then the page starts at
  // the top.

  const reloadScrollKey = "reload-page-scroll";
  const currentAddress = () => location.pathname + location.search;

  // restoreScrollAfterReload scrolls back after a reload by the button. The note is removed in any
  // case and only used for the same address (a reload may end up redirected, e.g. to the login).
  function restoreScrollAfterReload() {
    try {
      const savedPosition = JSON.parse(sessionStorage.getItem(reloadScrollKey));
      sessionStorage.removeItem(reloadScrollKey);
      if (savedPosition?.address === currentAddress()) scrollTo({ top: savedPosition.top, behavior: "instant" });
    } catch {
      // no storage: nothing to restore
    }
  }
  restoreScrollAfterReload();

  // forgetReloadScroll removes the note of a reload that does not happen.
  function forgetReloadScroll() {
    try {
      sessionStorage.removeItem(reloadScrollKey);
    } catch {
      // no storage: nothing to forget
    }
  }

  document.addEventListener("click", (event) => {
    const reloadButton = event.target.closest?.("[data-reload-page]");
    if (!reloadButton) return;
    reloadButton.setAttribute("aria-busy", "true"); // the icon turns (CSS)
    try {
      sessionStorage.setItem(reloadScrollKey, JSON.stringify({ address: currentAddress(), top: scrollY }));
    } catch {
      // no storage: reload without keeping the position
    }
    // An editor with unsaved changes asks first. Whoever stays must not see the icon turn on, nor find the
    // page scrolled when it is loaded again later; the timer waits until the question is answered. It runs for
    // whoever leaves as well (no event tells the two apart), so the page then starts at the top. Added only
    // now, so it runs after the listener of the editor.
    window.addEventListener(
      "beforeunload",
      (leaveEvent) => {
        if (!leaveEvent.defaultPrevented) return;
        setTimeout(() => {
          reloadButton.removeAttribute("aria-busy");
          forgetReloadScroll();
        });
      },
      { once: true },
    );
    location.replace(currentAddress());
  });

  // A form without HTMX that must not be sent twice (data-submit-once), such as the login: a one-time code is valid only
  // once, so the second click of a double click would be a failed login. The lock ends when the page is shown again: Firefox keeps a
  // locked button even when the page is loaded anew, so not only for a page from the cache. It also ends after ten seconds, because
  // the page is not shown again if somebody stops loading (Esc).
  document.addEventListener("submit", (event) => {
    if (event.defaultPrevented || !event.target.matches("[data-submit-once]")) return;
    const buttons = submitOnceButtons(event.target);
    buttons.forEach((button) => (button.disabled = true));
    setTimeout(() => buttons.forEach((button) => (button.disabled = false)), 10000);
  });
  window.addEventListener("pageshow", () => submitOnceButtons(document).forEach((button) => (button.disabled = false)));

  // submitOnceButtons returns the submit buttons of the forms that are only sent once: in container or container itself.
  function submitOnceButtons(container) {
    const buttons = [...container.querySelectorAll('button[type="submit"]')];
    return buttons.filter((button) => button.form?.matches("[data-submit-once]"));
  }

  // A page brought back by "back" or "forward" from the browser's cache keeps its state: the icon must
  // not go on turning there, and a form that was sent and led to another page must be usable again.
  window.addEventListener("pageshow", (event) => {
    if (!event.persisted) return;
    document.querySelectorAll("[data-reload-page]").forEach((reloadButton) => reloadButton.removeAttribute("aria-busy"));
    unlockSentForms();
  });

  // unlockSentForms ends the lock htmx put on a form before it sent it (hx-disabled-elt) and keeps when
  // the answer leads to another page. An editor (its text must not be refilled, autocomplete="off") has
  // saved its text: the page is loaded anew, so that the same text is not created a second time. Any
  // other form becomes a fresh copy, because an editor on the same page may hold text that is not saved;
  // only removing the lock is not enough, htmx goes on counting the request of the old element.
  function unlockSentForms() {
    const sentForms = [...document.querySelectorAll("[data-disabled-by-htmx]")].map((button) => button.closest("form"));
    if (sentForms.some((form) => form.autocomplete === "off")) {
      location.reload();
      return;
    }
    sentForms.forEach((form) => {
      const freshForm = form.cloneNode(true);
      freshForm.classList.remove("htmx-request");
      freshForm.querySelectorAll("[data-disabled-by-htmx]").forEach((button) => {
        button.removeAttribute("disabled");
        button.removeAttribute("data-disabled-by-htmx");
      });
      form.replaceWith(freshForm);
      htmx.process(freshForm);
    });
  }

  // ---------- Push messages ----------
  //
  // Mein Konto → Benachrichtigungen offers "Auf diesem Gerät aktivieren" (the button [data-push-subscribe]).
  // The browser can only receive push messages on a secure connection with a service worker and
  // the Push API (on the iPhone only in an app added to the home screen); then the class can-push
  // on <html> makes the CSS show the button, otherwise a hint stands in its place.
  //
  // A click asks for the permission, asks the browser's push service for a subscription with the
  // server's public key (data-push-public-key on the block) and posts it to the server, which
  // stores it for this login. The request carries HX-Request so that an error comes back as
  // plain text, which becomes a toast; success is 204 plus a flash message on the reloaded page.

  const isPushSupported =
    window.isSecureContext && "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;
  if (isPushSupported) document.documentElement.classList.add("can-push");

  // decodeBase64Url reads the unpadded URL-safe base64 of the server key into bytes.
  function decodeBase64Url(text) {
    const padded = text.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(text.length / 4) * 4, "=");
    return Uint8Array.from(atob(padded), (character) => character.charCodeAt(0));
  }

  // isSubscribedWithKey reports whether an existing subscription was made with this server key (after
  // new keys under Admin → Web-Push it was not, and has to be replaced).
  function isSubscribedWithKey(subscription, serverKey) {
    const subscribedKey = new Uint8Array(subscription.options.applicationServerKey || []);
    return subscribedKey.length === serverKey.length && subscribedKey.every((byte, index) => byte === serverKey[index]);
  }

  // subscribeThisDevice does the whole way for one click and shows the outcome.
  async function subscribeThisDevice(publicKey) {
    // 1. Permission
    if ((await Notification.requestPermission()) !== "granted") {
      showToast("error", clientMessage("push_permission_denied"));
      return;
    }

    // 2. Subscription at the browser's push service
    const serverKey = decodeBase64Url(publicKey);
    const registration = await navigator.serviceWorker.ready;
    let subscription = await registration.pushManager.getSubscription();
    if (subscription && !isSubscribedWithKey(subscription, serverKey)) {
      await subscription.unsubscribe();
      subscription = null;
    }
    subscription ??= await registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: serverKey });

    // 3. Tell the server. URL-encoded like a form (see the order list above)
    const details = subscription.toJSON();
    const response = await fetch("/account/push/subscriptions", {
      method: "POST",
      headers: { "HX-Request": "true" },
      body: new URLSearchParams({ endpoint: details.endpoint, p256dh: details.keys.p256dh, auth: details.keys.auth }),
    });
    if (response.ok && !response.redirected) {
      location.reload();
    } else if (response.redirected || response.status === 401) {
      showToast("error", clientMessage("session_expired"));
    } else {
      showToast("error", (await response.text()).trim() || clientMessage("http_error", { status: response.status }));
    }
  }

  document.addEventListener("click", async (event) => {
    const subscribeButton = event.target.closest?.("[data-push-subscribe]");
    if (!subscribeButton) return;
    subscribeButton.disabled = true;
    try {
      await subscribeThisDevice(subscribeButton.closest("[data-push-public-key]").dataset.pushPublicKey);
    } catch {
      showToast("error", clientMessage("push_failed"));
    } finally {
      subscribeButton.disabled = false;
    }
  });

  // ---------- Questions in a dialog of the page ----------
  //
  // A page with the fragment confirm_dialog gets the questions of hx-confirm there, any other page in
  // the browser's own dialog. That one leaves full screen (check-in desk), and browsers let people
  // switch it off after a few times – choosing a seat would then silently do nothing. Questions of admin
  // and management stay in the browser's dialog on every page except the desk.

  const confirmDialog = document.querySelector("[data-confirm-dialog]");
  if (confirmDialog) setUpConfirmDialog(confirmDialog);

  function setUpConfirmDialog(dialog) {
    // The desk is recognised by its search field, which no theme can write (themes must not contain
    // <input>). The address is not enough: a theme's own error page appears under it, too.
    const isCheckInDesk = document.querySelector("input[data-check-in-query]") !== null;

    document.body.addEventListener("htmx:confirm", (event) => {
      const { question, path, issueRequest } = event.detail;
      if (!question) return;
      // A theme can put buttons of admin and management on a public page, and its theme.css can hide
      // what this dialog says. Those keep the browser's dialog, which no theme can change.
      const isDeskAction = isCheckInDesk && path.startsWith("/management/check-in/");
      if (!isDeskAction && /^\/(admin|management)\//.test(path)) return;

      event.preventDefault();
      dialog.querySelector("[data-confirm-question]").textContent = question;
      dialog.returnValue = ""; // Esc leaves it empty
      dialog.addEventListener(
        "close",
        () => {
          if (dialog.returnValue === "confirm") issueRequest(true);
        },
        { once: true },
      );
      dialog.showModal();
    });
  }

  // ---------- Check-in desk ----------
  //
  // The desk (Verwaltung → Check-in) is worked with a card reader, which types the number of a
  // card and presses Enter. So the search field must have the focus whenever no button or field
  // is meant: after every action, and as soon as somebody types while nothing takes text. What
  // gets the focus after a card scan or a click is decided by the server (autofocus, which htmx
  // honours in swapped content).

  const checkInDesk = document.querySelector("[data-check-in-desk]");
  if (checkInDesk) setUpCheckInDesk(checkInDesk);

  function setUpCheckInDesk(desk) {
    const searchField = desk.querySelector("[data-check-in-query]");
    const personPanel = desk.querySelector("#check-in-person");

    // focusSearch selects the old text, so the next scan or name replaces it.
    const focusSearch = () => {
      searchField.focus();
      searchField.select();
    };

    // Enter (a card reader sends it after the number) marks the text as well: a scan that ends
    // without a focused button – the person is checked in already, the card is unknown – leaves
    // the focus here, and the next card must not be appended to this one.
    searchField.form.addEventListener("submit", () => searchField.select());

    // 1. After an action (checking in, saving …) back to the search; an [autofocus] field of the
    // answer (form errors) takes over when htmx settles. After opening a person show the panel.
    document.body.addEventListener("htmx:afterRequest", (event) => {
      const request = event.detail.requestConfig;
      if (request.verb !== "get") {
        focusSearch();
      } else if (event.detail.target === personPanel && event.detail.successful) {
        // Narrow screens: the panel is above the list, out of sight if a row further down was
        // clicked. Beside the list it sticks to the window – scrolling would only hide the top bar.
        if (personPanel.getBoundingClientRect().top < 0) personPanel.scrollIntoView({ block: "start" });
      }
    });

    // 2. Typing while a button or nothing has the focus goes into the search field. Without this
    // a scan would be lost – and its Enter would press the focused button, checking in whoever
    // was open before. Space is left to the buttons (card numbers have none).
    document.addEventListener("keydown", (event) => {
      if (event.altKey || event.ctrlKey || event.metaKey || event.key.length !== 1 || event.key === " ") return;
      if (event.target.closest?.("input, textarea, select, dialog")) return;
      focusSearch();
    });

    // 3. "Schließen" in the person panel puts the hint back
    desk.addEventListener("click", (event) => {
      if (!event.target.closest("[data-check-in-close]")) return;
      personPanel.replaceChildren(desk.querySelector("[data-check-in-empty]").content.cloneNode(true));
      focusSearch();
    });

    // 4. Full screen (the browser hides its own bars); Esc leaves it
    const fullScreenButton = desk.querySelector("[data-full-screen-toggle]");
    if (document.fullscreenEnabled) document.documentElement.classList.add("can-full-screen");
    fullScreenButton.addEventListener("click", () => {
      const change = document.fullscreenElement ? document.exitFullscreen() : document.documentElement.requestFullscreen();
      change.catch(() => {
        // refused by the browser: the desk works as before
      });
    });
    document.addEventListener("fullscreenchange", () => {
      fullScreenButton.setAttribute("aria-pressed", String(Boolean(document.fullscreenElement)));
    });
  }

  // ---------- Image view: arrow keys and Esc ----------
  //
  // ← / → click the links with data-nav-previous / data-nav-next, Esc data-nav-up
  // (back to the album). In input fields the keys are left alone.

  document.addEventListener("keydown", (event) => {
    if (event.altKey || event.ctrlKey || event.metaKey || event.target.closest?.("input, textarea, select, [contenteditable]")) return;
    const linkSelector = { ArrowLeft: "[data-nav-previous]", ArrowRight: "[data-nav-next]", Escape: "[data-nav-up]" }[event.key];
    const navigationLink = linkSelector && document.querySelector(linkSelector);
    if (navigationLink) {
      event.preventDefault();
      navigationLink.click();
    }
  });
})();
