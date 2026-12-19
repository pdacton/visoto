// Chat functionality for the right sidebar AI assistant

(function() {
  'use strict';

  let resourceData = null;
  let chatHistory = [];
  let isProcessing = false;
  let models = [];        // every configured model (#chat-models-config)
  let access = {};        // what this visitor may use: { premium, keys } (accounts.js)
  let selectedModel = ''; // the chosen model's id

  // accounts.js (commercial edition) passes the visitor's plan and stored
  // keys here once /api/me answers; before that only instance models show.
  window.VisotoChat = {
    setAccess: function (a) {
      access = a || {};
      renderModelPicker();
    }
  };

  // Initialize chat when DOM is ready
  document.addEventListener('DOMContentLoaded', function() {
    // Only initialize if we have resource data
    const dataElement = document.getElementById('resource-data');
    if (!dataElement) {
      // No resource page, show a message
      showNoResourceMessage();
      return;
    }

    try {
      // The data is double-JSON-encoded, so we need to parse twice
      let rawData = JSON.parse(dataElement.textContent);
      // If it's a string, parse it again
      if (typeof rawData === 'string') {
        rawData = JSON.parse(rawData);
      }
      resourceData = rawData;
    } catch (e) {
      console.error('Failed to parse resource data:', e);
      showNoResourceMessage();
      return;
    }

    initializeChat();
  });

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

    // If we have history, render it
    if (chatHistory.length > 0) {
      renderHistory();
    } else {
      // Only trigger auto-summary if the sidebar is currently open
      if (localStorage.getItem('rightSidebarOpen') === 'true') {
        generateAutoSummary();
      } else {
        // Defer auto-summary until the sidebar is opened for the first time
        const toggle = document.getElementById('right-sidebar-toggle');
        if (toggle) {
          toggle.addEventListener('click', function onFirstOpen() {
            toggle.removeEventListener('click', onFirstOpen);
            // Small delay to let the sidebar finish opening
            setTimeout(function() {
              if (chatHistory.length === 0 && !isProcessing) {
                generateAutoSummary();
              }
            }, 300);
          });
        }
      }
    }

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
      clearButton.addEventListener('click', function() {
        if (confirm('Clear all chat history for this resource?')) {
          clearChatHistory();
        }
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
    if (window.visotoChatAccess) access = window.visotoChatAccess;
    const select = document.getElementById('chat-model');
    if (select) {
      select.addEventListener('change', function () {
        if (select.value === selectedModel) return;
        selectedModel = select.value;
        localStorage.setItem(VisotoChatModels.STORAGE_KEY, selectedModel);
        // A new model starts a new conversation: providers do not share history (AG-11).
        clearChatHistory();
      });
    }
    renderModelPicker();
  }

  function renderModelPicker() {
    const list = VisotoChatModels.usable(models, access);
    selectedModel = VisotoChatModels.choose(models, access, localStorage.getItem(VisotoChatModels.STORAGE_KEY));
    const wrap = document.querySelector('[data-chat-model-picker]');
    const select = document.getElementById('chat-model');
    if (!wrap || !select) return;
    select.textContent = '';
    list.forEach(m => {
      const opt = document.createElement('option');
      opt.value = m.id;
      opt.textContent = m.label || m.id;
      opt.selected = m.id === selectedModel;
      select.appendChild(opt);
    });
    wrap.classList.toggle('d-none', list.length < 2);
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
    const key = getChatStorageKey();
    const data = {
      resourceIRI: resourceData.ResourceIRI,
      messages: chatHistory.slice(-50), // Keep last 50 messages
      timestamp: new Date().toISOString()
    };
    localStorage.setItem(key, JSON.stringify(data));
  }

  function getChatStorageKey() {
    // Create a safe key from the resource IRI
    const iri = resourceData.ResourceIRI;
    return `chat_history_${btoa(iri).replace(/[^a-zA-Z0-9]/g, '_')}`;
  }

  function clearChatHistory() {
    chatHistory = [];
    const key = getChatStorageKey();
    localStorage.removeItem(key);

    // Clear UI
    const chatMessages = document.getElementById('chat-messages');
    chatMessages.innerHTML = '';

    // Regenerate summary
    generateAutoSummary();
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

  function generateAutoSummary() {
    const summaryMessage = 'Please provide a 2-sentence summary of this resource.';
    sendMessage(summaryMessage, true);
  }

  function sendMessage(message, isAutoSummary = false) {
    if (isProcessing) return;

    isProcessing = true;

    // Add user message to UI (unless it's auto-summary)
    if (!isAutoSummary) {
      addUserMessage(message);
      chatHistory.push({ role: 'user', content: message });
    }

    // Show loading indicator
    showLoadingIndicator();

    // Disable input
    const chatInput = document.getElementById('chat-input');
    const chatSend = document.getElementById('chat-send');
    if (chatInput) chatInput.disabled = true;
    if (chatSend) chatSend.disabled = true;

    // Get accept language from browser
    const acceptLanguage = navigator.language || 'en';

    // The active endpoint's slug; the server resolves it (empty → default).
    const selectedSlug = (typeof activeEndpointSlug === 'function') ? activeEndpointSlug() : '';

    // Prepare request
    const requestData = {
      resourceIRI: resourceData.ResourceIRI,
      message: message,
      history: chatHistory,
      data: resourceData.QueryResults || {},
      acceptLanguage: acceptLanguage,
      endpoint: selectedSlug,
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
        chatHistory.push({ role: 'assistant', content: data.response });
        saveChatHistory();
      }
    })
    .catch(error => {
      console.error('Chat API error:', error);
      hideLoadingIndicator();
      // Don't show error if it's the configuration error (already shown)
      if (error.message !== 'Service not configured') {
        addErrorMessage('Failed to connect to chat service. Please try again.');
      }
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
      // Service unavailable: no model configured.
      if (response.status === 503) {
        hideLoadingIndicator();
        showConfigurationMessage();
        return Promise.reject(new Error('Service not configured'));
      }
      return response.json();
    });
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

  // One line per tool the model ran, under the spinner (AG-38).
  function showProgress(tools) {
    const loading = document.getElementById('chat-loading');
    if (!loading) return;
    const bubble = loading.querySelector('.chat-bubble') || loading;
    tools.forEach(name => {
      const line = document.createElement('div');
      line.className = 'small text-muted chat-progress';
      line.textContent = vsT('js.chat.progress', 'Using {tool}…').replace('{tool}', String(name).replace(/_/g, ' '));
      bubble.appendChild(line);
    });
    scrollToBottom();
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
      default: return data.error;
    }
    return text.replace('{model}', modelLabel(selectedModel));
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
    errorDiv.innerHTML = `<strong>Error:</strong> ${escapeHtml(content)}`;
    chatMessages.appendChild(errorDiv);
    scrollToBottom();
  }

  function showNoResourceMessage() {
    const chatMessages = document.getElementById('chat-messages');
    if (!chatMessages) return;

    // Remove initial placeholder if present
    const initial = document.getElementById('chat-initial');
    if (initial) {
      initial.remove();
    }

    const infoDiv = document.createElement('div');
    infoDiv.className = 'alert alert-info mb-3';
    infoDiv.innerHTML = `
      <h4 class="alert-heading"><i data-lucide="info" class="me-2"></i>${vsT('js.chat.title', 'Resource Assistant')}</h4>
      <p>${vsT('js.chat.intro', 'The chat assistant helps you understand RDF resources.')}</p>
      <p class="mb-0">${vsT('js.chat.noResource', 'Navigate to a resource page to start chatting!')}</p>
    `;
    chatMessages.appendChild(infoDiv);

    // Re-initialize lucide icons
    if (typeof lucide !== 'undefined') {
      lucide.createIcons();
    }

    scrollToBottom();
  }

  function showConfigurationMessage() {
    const chatMessages = document.getElementById('chat-messages');

    // Remove initial placeholder if present
    const initial = document.getElementById('chat-initial');
    if (initial) {
      initial.remove();
    }

    const configDiv = document.createElement('div');
    configDiv.className = 'alert alert-warning mb-3';
    configDiv.innerHTML = `
      <h4 class="alert-heading"><i data-lucide="circle-exclamation-point" class="me-2"></i>Chat Not Configured</h4>
      <p>The AI chat assistant requires a Google Gemini API key to function.</p>
      <hr>
      <p class="mb-2"><strong>To enable the chat:</strong></p>
      <ol class="mb-3">
        <li>Visit <a href="https://aistudio.google.com/app/apikey" target="_blank" rel="noopener">Google AI Studio</a></li>
        <li>Generate a free Gemini API key</li>
        <li>Add the key to <code>visoto.config</code>:
          <pre class="mt-2 mb-0"><code>gemini_api_key = "YOUR_API_KEY_HERE"</code></pre>
        </li>
        <li>Restart the server</li>
      </ol>
      <p class="mb-0 text-muted small">The API key is stored securely on the server and never exposed to the browser.</p>
    `;
    chatMessages.appendChild(configDiv);

    // Re-initialize lucide icons for the new alert icon
    if (typeof lucide !== 'undefined') {
      lucide.createIcons();
    }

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

    if (shouldScroll) {
      scrollToBottom();
    }
  }

  function showLoadingIndicator() {
    // The "Thinking…" bubble takes over from the initial placeholder, so
    // there is never a second spinner while a prompt runs.
    document.getElementById('chat-initial')?.remove();
    const chatMessages = document.getElementById('chat-messages');
    const loadingDiv = document.createElement('div');
    loadingDiv.id = 'chat-loading';
    loadingDiv.className = 'chat-message assistant';
    loadingDiv.innerHTML = `
      <div class="chat-bubble assistant">
        <div class="spinner-border spinner-border-sm me-2" role="status">
          <span class="visually-hidden">Loading...</span>
        </div>
        <span class="text-muted">Thinking...</span>
      </div>
    `;
    chatMessages.appendChild(loadingDiv);
    scrollToBottom();
  }

  function hideLoadingIndicator() {
    const loading = document.getElementById('chat-loading');
    if (loading) {
      loading.remove();
    }
    // Also remove the initial "Analyzing resource..." placeholder if still present
    const initial = document.getElementById('chat-initial');
    if (initial) {
      initial.remove();
    }
  }

  function scrollToBottom() {
    const chatMessages = document.getElementById('chat-messages');
    if (chatMessages) {
      chatMessages.scrollTop = chatMessages.scrollHeight;
    }
  }

  // Untrusted model output → safe HTML (static/js/chat-markdown.js, AG-46).
  function parseMarkdown(text) {
    return window.VisotoChatMarkdown.render(text, window.location.origin);
  }

  function escapeHtml(text) {
    const div = document.createElement('div');
    div.textContent = text;
    return div.innerHTML;
  }

})();
