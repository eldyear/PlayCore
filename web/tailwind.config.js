// Стили панели собираются заранее: web/build-css.sh
// Цвета — переменные из web/input.css (день и ночь).
const c = name => `rgb(var(--${name}) / <alpha-value>)`;
module.exports = {
  content: ['./templates/index.html'],
  theme: {
    borderRadius: { none: '0', sm: '2px', DEFAULT: '2px', md: '2px', lg: '2px', xl: '2px', '2xl': '2px', full: '9999px' },
    boxShadow: { none: 'none', lg: 'none', '2xl': '0 24px 60px -16px rgb(4 25 24 / .5)' },
    extend: {
      fontFamily: { sans: ['Commissioner', 'system-ui', 'sans-serif'], num: ['Tektur', 'Commissioner', 'sans-serif'] },
      fontSize: { xs: ['13px', '18px'], sm: ['15px', '21px'], base: ['16px', '23px'] },
      colors: { vx: Object.fromEntries(['floor', 'plate', 'well', 'line', 'ink', 'ink2', 'ink3', 'link', 'act', 'onact', 'play', 'warn', 'warnt', 'book', 'bad', 'bar', 'onbar'].map(n => [n, c(n)])) }
    }
  }
};
