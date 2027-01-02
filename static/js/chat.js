// Otto, the assistant in the right sidebar. It is on every page: the server
// searches the whole active endpoint, and gets the page the visitor is on only
// as context for "this". One conversation per endpoint, kept in localStorage,
// goes along from page to page.

(function() {
  'use strict';

  let chatHistory = [];
  const MAX_KEPT = 50;    // messages kept in the browser
  let isProcessing = false;
  let models = [];        // every configured model (#chat-models-config)
  let access = {};        // what this visitor may use: { premium, keys } (accounts.js)
  // The last known access, so the picker is there from the first paint of the
  // next page. Only a hint: accounts.js corrects it, the server checks it.
  const ACCESS_KEY = 'visoto-chat-access';
  let selectedModel = ''; // the chosen model's id

  // accounts.js (commercial edition) passes the visitor's plan and stored
  // keys here once /api/me answers; before that only instance models show.
  window.VisotoChat = {
    setAccess: function (a) {
      access = a || {};
      try { sessionStorage.setItem(ACCESS_KEY, JSON.stringify(access)); } catch (e) { /* private mode */ }
      renderModelPicker();
    }
  };


  function initializeChat() {
    const chatForm = document.getElementById('chat-form');
    const chatInput = document.getElementById('chat-input');
    const chatMessages = document.getElementById('chat-messages');
    const clearButton = document.getElementById('chat-clear');

    if (!chatForm || !chatInput || !chatMessages) {
      return;
    }

    initModelPicker();

    // Load chat history from localStorage
    loadChatHistory();

    if (chatHistory.length > 0) {
      renderHistory();
    } else {
      showWelcome();
    }

    keepAtEnd(chatMessages);

    // Handle form submission
    chatForm.addEventListener('submit', function(e) {
      e.preventDefault();
      const message = chatInput.value.trim();
      if (message && !isProcessing) {
        sendMessage(message);
        chatInput.value = '';
      }
    });

    // Handle clear button
    if (clearButton) {
      clearButton.addEventListener('click', function(e) {
        e.preventDefault();
        if (confirm(vsT('js.chat.confirmClear', 'Delete this conversation?'))) clearChatHistory();
      });
    }
  }

  // ---- model picker (AG-11, AG-12) ----

  function initModelPicker() {
    const island = document.getElementById('chat-models-config');
    try {
      models = island ? (JSON.parse(island.innerHTML.trim()) || []) : [];
    } catch (e) {
      console.error('chat: bad model list', e);
      models = [];
    }
    try { access = JSON.parse(sessionStorage.getItem(ACCESS_KEY)) || {}; } catch (e) { access = {}; }
    renderModelPicker();
  }

  function renderModelPicker() {
    const list = VisotoChatModels.usable(models, access);
    selectedModel = VisotoChatModels.choose(models, access, localStorage.getItem(VisotoChatModels.STORAGE_KEY));
    const wrap = document.querySelector('[data-chat-model-picker]');
    if (!wrap) return;
    wrap.querySelector('[data-chat-model-name]').textContent = modelLabel(selectedModel);
    wrap.querySelector('[data-chat-model-menu]').replaceChildren(...list.map(m => {
      const item = document.createElement('button');
      item.type = 'button';
      item.className = 'dropdown-item';
      item.textContent = m.label || m.id;
      if (m.id === selectedModel) {
        item.classList.add('active');
        item.setAttribute('aria-current', 'true');
      }
      item.addEventListener('click', () => chooseModel(m.id));
      return item;
    }));
    wrap.classList.toggle('d-none', list.length < 2);
  }

  function chooseModel(id) {
    if (id === selectedModel) return;
    localStorage.setItem(VisotoChatModels.STORAGE_KEY, id);
    renderModelPicker();
    // A new model starts a new conversation: providers do not share history (AG-11).
    clearChatHistory();
  }

  function modelLabel(id) {
    const m = models.find(x => x.id === id);
    return m ? (m.label || m.id) : id;
  }

  function loadChatHistory() {
    const key = getChatStorageKey();
    const stored = localStorage.getItem(key);
    if (stored) {
      try {
        const data = JSON.parse(stored);
        chatHistory = data.messages || [];
      } catch (e) {
        console.error('Failed to load chat history:', e);
        chatHistory = [];
      }
    }
  }

  function saveChatHistory() {
    try {
      localStorage.setItem(getChatStorageKey(), JSON.stringify({ messages: chatHistory.slice(-MAX_KEPT) }));
    } catch (e) {
      console.warn('chat: cannot store the conversation', e);
    }
  }

  function endpointSlug() {
    return (typeof activeEndpointSlug === 'function') ? activeEndpointSlug() : '';
  }

  function getChatStorageKey() {
    return 'visoto-otto-' + endpointSlug();
  }

  function clearChatHistory() {
    chatHistory = [];
    localStorage.removeItem(getChatStorageKey());
    document.getElementById('chat-messages').textContent = '';
    showWelcome();
  }

  // Where the visitor is: "this" in a question means it.
  function currentPage() {
    const heading = document.querySelector('.page-header h1');
    return {
      path: window.location.pathname,
      title: heading ? heading.textContent.trim().slice(0, 200) : '',
      iri: document.getElementById('chat-messages').dataset.resourceIri || ''
    };
  }

  // An empty conversation offers questions to click. Nothing is sent to a
  // model before the visitor asks.
  function showWelcome() {
    const chatMessages = document.getElementById('chat-messages');
    const intro = document.createElement('p');
    intro.className = 'text-secondary';
    intro.textContent = vsT('js.chat.intro', 'Ask me anything about the data here, or about how to use Visoto.');
    const list = document.createElement('div');
    list.className = 'd-grid gap-2';
    const starters = currentPage().iri
      ? [vsT('js.chat.starter.summary', 'Summarise this page in two sentences.'),
         vsT('js.chat.starter.related', 'What is this connected to?')]
      : [vsT('js.chat.starter.data', 'What data can I find here?')];
    starters.push(vsT('js.chat.starter.help', 'What can I do with Visoto?'));
    starters.forEach(text => {
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'btn btn-outline-primary btn-sm text-wrap text-start';
      button.textContent = text;
      button.addEventListener('click', () => sendMessage(text));
      list.appendChild(button);
    });
    const wrap = document.createElement('div');
    wrap.id = 'chat-initial';
    wrap.append(intro, list);
    chatMessages.appendChild(wrap);
  }

  function renderHistory() {
    const chatMessages = document.getElementById('chat-messages');
    const initial = document.getElementById('chat-initial');
    if (initial) {
      initial.remove();
    }

    chatMessages.innerHTML = '';

    chatHistory.forEach(msg => {
      appendMessage(msg.role, msg.content, false);
    });

    scrollToBottom();
  }

  function sendMessage(message) {
    if (isProcessing) return;

    isProcessing = true;
    const earlier = chatHistory.slice();
    addUserMessage(message);

    // Show loading indicator
    showLoadingIndicator();

    // Disable input
    const chatInput = document.getElementById('chat-input');
    const chatSend = document.getElementById('chat-send');
    if (chatInput) chatInput.disabled = true;
    if (chatSend) chatSend.disabled = true;

    const requestData = {
      page: currentPage(),
      message: message,
      history: earlier,
      acceptLanguage: document.documentElement.lang || navigator.language || 'en',
      endpoint: endpointSlug(),
      model: selectedModel
    };

    // Call the API one step at a time (one model turn plus its tools): while
    // the model works, the server answers status "working" with the tools it
    // ran and a signed state to post back.
    runPrompt(requestData)
    .then(data => {
      hideLoadingIndicator();

      if (data.error) {
        addErrorMessage(chatErrorText(data));
      } else {
        addAssistantMessage(data.response);
        addAnswerMeta(data);
        // Both at once: a question that failed is not part of the conversation.
        chatHistory.push({ role: 'user', content: message }, { role: 'assistant', content: data.response });
        saveChatHistory();
      }
    })
    .catch(error => {
      console.error('Chat API error:', error);
      hideLoadingIndicator();
      addErrorMessage(vsT('js.chat.error.unavailable', 'The chat is not available right now. Please try again later.'));
    })
    .finally(() => {
      isProcessing = false;
      if (chatInput) chatInput.disabled = false;
      if (chatSend) chatSend.disabled = false;
      if (chatInput) chatInput.focus();
    });
  }

  function postChat(body) {
    return fetch('/api/chat', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body)
    }).then(response => {
      // A failure carries a code in its body, which says more than the status.
      // Without a JSON body the answer came from a proxy, not from Visoto.
      return response.json().catch(() => ({ error: 'HTTP ' + response.status, code: 'unavailable' }));
    }, () => ({ error: 'offline', code: 'offline' })); // no answer from Visoto at all
  }

  function runPrompt(body) {
    return postChat(body).then(data => {
      if (data.status === 'working' && data.state) {
        showProgress(data.progress || []);
        return runPrompt({ state: data.state });
      }
      return data;
    });
  }

  // One line per step under the spinner (AG-38), in the visitor's words.
  function showProgress(tools) {
    const loading = document.getElementById('chat-loading');
    if (!loading) return;
    const bubble = loading.querySelector('.chat-bubble') || loading;
    new Set(tools.map(progressText)).forEach(text => {
      const line = document.createElement('div');
      line.className = 'small text-secondary chat-progress';
      line.textContent = text;
      bubble.appendChild(line);
    });
    scrollToBottom();
  }

  function progressText(tool) {
    switch (tool) {
      case 'search_by_label': return vsT('js.chat.step.search', 'Searching by name…');
      case 'find_datasets': return vsT('js.chat.step.datasets', 'Looking for matching data…');
      case 'describe': return vsT('js.chat.step.describe', 'Reading what the data describes…');
      case 'run_sparql_query': return vsT('js.chat.step.query', 'Querying the data…');
      case 'visoto_help': return vsT('js.chat.step.help', 'Looking it up in the Visoto help…');
      default: return vsT('js.chat.step.other', 'Exploring the data source…');
    }
  }

  // Which model answered, whose key paid, and why another model answered
  // than the one chosen (AG-15).
  function addAnswerMeta(data) {
    if (!data.model) return;
    const bubbles = document.querySelectorAll('.chat-message.assistant');
    const last = bubbles[bubbles.length - 1];
    if (!last) return;
    const meta = document.createElement('div');
    meta.className = 'small text-muted mt-1 chat-answer-meta';
    let text = modelLabel(data.model);
    if (data.key === 'user') text += ' · ' + vsT('js.chat.yourKey', 'your key');
    meta.textContent = text;
    if (data.notice && data.notice.indexOf('fallback:') === 0) {
      const note = document.createElement('div');
      note.textContent = fallbackText(data.notice.slice('fallback:'.length));
      meta.appendChild(note);
    }
    last.appendChild(meta);
  }

  // Why the default model answered instead of the chosen one. Literal vsT
  // calls, so the i18n tests can see every key.
  function fallbackText(reason) {
    switch (reason) {
      case 'sign_in': return vsT('js.chat.fallback.signIn', 'Sign in to use your chosen model — the default model answered.');
      case 'premium': return vsT('js.chat.fallback.premium', 'Your chosen model needs the premium plan — the default model answered.');
      case 'no_key': return vsT('js.chat.fallback.noKey', 'Your chosen model needs your own API key — the default model answered.');
      case 'quota': return vsT('js.chat.fallback.quota', 'Your quota for the chosen model is used up — the default model answered.');
      default: return vsT('js.chat.fallback.retired', 'Your chosen model is no longer offered — the default model answered.');
    }
  }

  // The server's English message, translated when its code is known.
  function chatErrorText(data) {
    let text;
    switch (data.code) {
      case 'sign_in': text = vsT('js.chat.error.signIn', 'Sign in to ask questions.'); break;
      case 'quota': text = vsT('js.chat.error.quota', 'Your chat quota for today is used up.'); break;
      case 'premium':
      case 'no_key': text = vsT('js.chat.error.noModel', 'No chat model is available to you.'); break;
      case 'state': text = vsT('js.chat.error.state', 'This answer could not be continued. Please ask again.'); break;
      case 'rate_limited': text = vsT('js.chat.error.rateLimited', 'Rate limit reached. Please wait a moment and try again.'); break;
      case 'refused': text = vsT('js.chat.error.refused', 'The model declined to answer this request.'); break;
      case 'invalid_key': text = vsT('js.chat.error.invalidKey', 'Your API key for {model} was rejected. Check it on your account page.'); break;
      case 'no_model_access': text = vsT('js.chat.error.noModelAccess', 'Your API key cannot use {model}. Check its permissions with the provider.'); break;
      case 'spending_limit': text = vsT('js.chat.error.spendingLimit', 'Your account with the provider of {model} has no credit left.'); break;
      case 'unavailable': text = vsT('js.chat.error.unavailable', 'The chat is not available right now. Please try again later.'); break;
      case 'overloaded': text = vsT('js.chat.error.overloaded', '{model} is overloaded right now. Please try again in a few minutes.'); break;
      case 'timeout': text = vsT('js.chat.error.timeout', '{model} took too long to answer. Please try again, or ask a simpler question.'); break;
      case 'unreachable': text = vsT('js.chat.error.unreachable', 'Visoto cannot reach {model} right now. Please try again later.'); break;
      case 'no_answer': text = vsT('js.chat.error.noAnswer', '{model} did not come up with an answer. Try a more specific question.'); break;
      case 'provider_error': text = vsT('js.chat.error.provider', '{model} reported an unexpected error. Please try again; if it keeps happening, rephrase the question or start a new conversation.'); break;
      case 'offline': text = vsT('js.chat.error.offline', 'No connection to Visoto. Check your internet connection and try again.'); break;
      case 'internal': text = vsT('js.chat.error.internal', 'Visoto could not continue this answer because of an internal error. Please ask again.'); break;
      case 'not_configured': text = vsT('js.chat.notConfigured', 'No AI model is set up on this server. An administrator can add one in visoto.config, section [ai].'); break;
      default: return data.error;
    }
    return text.replace('{model}', modelLabel(data.model || selectedModel));
  }

  function addUserMessage(content) {
    appendMessage('user', content, true);
  }

  function addAssistantMessage(content) {
    appendMessage('assistant', content, true);
  }

  function addErrorMessage(content) {
    const chatMessages = document.getElementById('chat-messages');
    const errorDiv = document.createElement('div');
    errorDiv.className = 'alert alert-danger mb-3';
    errorDiv.textContent = content;
    chatMessages.appendChild(errorDiv);
    scrollToBottom();
  }

  function appendMessage(role, content, shouldScroll) {
    const chatMessages = document.getElementById('chat-messages');

    // Remove initial placeholder if present
    const initial = document.getElementById('chat-initial');
    if (initial) {
      initial.remove();
    }

    const messageDiv = document.createElement('div');
    messageDiv.className = `chat-message ${role}`;

    const bubbleDiv = document.createElement('div');
    bubbleDiv.className = `chat-bubble ${role}`;

    // Parse markdown and convert links
    bubbleDiv.innerHTML = parseMarkdown(content);

    messageDiv.appendChild(bubbleDiv);
    chatMessages.appendChild(messageDiv);
    sizes.observe(messageDiv);

    if (shouldScroll) {
      scrollToBottom();
    }
  }

  function showLoadingIndicator() {
    // The "Thinking…" bubble takes over from the starter questions.
    document.getElementById('chat-initial')?.remove();
    const chatMessages = document.getElementById('chat-messages');
    const loadingDiv = document.createElement('div');
    loadingDiv.id = 'chat-loading';
    loadingDiv.className = 'chat-message assistant';
    loadingDiv.innerHTML = `
      <div class="chat-bubble assistant">
        <div class="spinner-border spinner-border-sm me-2" role="status">
        </div>
        <span class="text-secondary"></span>
      </div>
    `;
    loadingDiv.querySelector('span').textContent = vsT('js.chat.thinking', 'Thinking…');
    chatMessages.appendChild(loadingDiv);
    scrollToBottom();
  }

  function hideLoadingIndicator() {
    const loading = document.getElementById('chat-loading');
    if (loading) {
      loading.remove();
    }
  }

  // The area shrinks and messages re-wrap after the first paint (icons, model
  // picker, fonts) and when the panel is resized; a reader at the last message
  // stays there. Only scrolling up lets go of the end.
  let atEnd = false;
  let lastTop = 0;
  const sizes = new ResizeObserver(() => { if (atEnd) scrollToBottom(); });
  function keepAtEnd(box) {
    box.addEventListener('scroll', () => {
      if (box.scrollTop + box.clientHeight >= box.scrollHeight - 2) atEnd = true;
      else if (box.scrollTop < lastTop) atEnd = false;
      lastTop = box.scrollTop;
    }, { passive: true });
    sizes.observe(box);
  }

  function scrollToBottom() {
    atEnd = true;
    const chatMessages = document.getElementById('chat-messages');
    if (chatMessages) {
      chatMessages.scrollTop = chatMessages.scrollHeight;
    }
  }

  // Untrusted model output → safe HTML (static/js/chat-markdown.js, AG-46).
  function parseMarkdown(text) {
    return window.VisotoChatMarkdown.render(text, window.location.origin);
  }

  // <vs-chat-start> closes the panel's markup, so the conversation is in place
  // before the browser first paints the page (see base.html).
  customElements.define('vs-chat-start', class extends HTMLElement {
    connectedCallback() { initializeChat(); }
  });

})();
