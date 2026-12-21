// assets/js/darkmode.js

document.addEventListener('DOMContentLoaded', function () {
  const themeToggle = document.getElementById('theme-toggle');
  const html = document.documentElement;

  // Helper to update icon and tooltip based on theme
  function updateThemeToggle(theme) {
    const themeIcon = themeToggle && themeToggle.querySelector('#theme-icon');

    // switch the icon
    if (themeIcon) {
      if (theme === 'dark') {
        themeIcon.setAttribute('data-lucide', 'sun');
        themeIcon.setAttribute('aria-label', vsT('js.theme.switchToLight', 'Switch to light mode'));
      } else {
        themeIcon.setAttribute('data-lucide', 'moon');
        themeIcon.setAttribute('aria-label', vsT('js.theme.switchToDark', 'Switch to dark mode'));
      }
      // Re-initialize lucide icons after changing the data-lucide attribute
      if (window.lucide) {
        window.lucide.createIcons();
      }
    }

    // switch the container of the icon
    if (!themeToggle) {
      // no topbar button on this page
    } else if (theme === 'dark') {
      var enableLight = vsT('js.theme.enableLight', 'Enable light mode');
      themeToggle.setAttribute('aria-label', enableLight);
      themeToggle.setAttribute('data-bs-original-title', enableLight);
    } else {
      var enableDark = vsT('js.theme.enableDark', 'Enable dark mode');
      themeToggle.setAttribute('aria-label', enableDark);
      themeToggle.setAttribute('data-bs-original-title', enableDark);
    }
    
    // The dark mode entry of the topbar's user menu (topbar.html, [data-theme-toggle]).
    document.querySelectorAll('[data-theme-toggle]').forEach(function (item) {
      var label = item.querySelector('[data-theme-toggle-label]');
      var icon = item.querySelector('[data-theme-toggle-icon]');
      if (label) label.textContent = theme === 'dark'
        ? vsT('js.theme.enableLight', 'Enable light mode')
        : vsT('js.theme.enableDark', 'Enable dark mode');
      if (icon) icon.setAttribute('data-lucide', theme === 'dark' ? 'sun' : 'moon');
    });
    if (window.lucide) window.lucide.createIcons();

    // If using Bootstrap tooltips, update the tooltip if already initialized
    // Note: Tabler exposes Bootstrap under tabler.bootstrap
    if (themeToggle && window.tabler && window.tabler.bootstrap && window.tabler.bootstrap.Tooltip) {
      const tooltip = window.tabler.bootstrap.Tooltip.getInstance(themeToggle);
      if (tooltip) tooltip.setContent({ '.tooltip-inner': themeToggle.getAttribute('data-bs-original-title') });
    }
  }

  // Load theme from localStorage if available
  const savedTheme = localStorage.getItem('bs-theme');
  const currentTheme = html.getAttribute('data-bs-theme');

  if (savedTheme) {
    // Only set attribute if it's different from current value to avoid triggering MutationObserver unnecessarily
    if (savedTheme !== currentTheme) {
      html.setAttribute('data-bs-theme', savedTheme);
    }
    updateThemeToggle(savedTheme);
  } else {
    // Set icon based on current theme (default)
    updateThemeToggle(currentTheme);
  }

  function toggleTheme(event) {
    event.preventDefault();
    const currentTheme = html.getAttribute('data-bs-theme');
    const newTheme = currentTheme === 'dark' ? 'light' : 'dark';
    html.setAttribute('data-bs-theme', newTheme);
    localStorage.setItem('bs-theme', newTheme);
    updateThemeToggle(newTheme);
  }
  themeToggle?.addEventListener('click', toggleTheme);
  document.querySelectorAll('[data-theme-toggle]').forEach(function (item) {
    item.addEventListener('click', toggleTheme);
  });
});
