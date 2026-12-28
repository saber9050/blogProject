<template>
  <footer class="site-footer">
    <a
      class="site-footer__link"
      href="https://beian.miit.gov.cn"
      target="_blank"
      rel="noopener noreferrer"
    >豫ICP备2026048734号-1</a>
  </footer>
</template>

<style scoped>
.site-footer {
  padding: 24px 16px 32px;
  text-align: center;
}

.site-footer__link {
  font-size: 0.8rem;
  color: var(--text-faint);
  text-decoration: none;
  transition: color 0.2s ease;
}

.site-footer__link:hover {
  color: var(--primary-700);
  text-decoration: underline;
}
</style>
