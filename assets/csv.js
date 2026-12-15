// The static example is also readable without JavaScript.
const titleInput = document.getElementById('book');
const rawRow = document.getElementById('raw-row');
const csvRow = document.getElementById('csv-row');

function showRows() {
  const title = titleInput.value;
  const field = /[",\r\n]/.test(title) ? '"' + title.replaceAll('"', '""') + '"' : title;
  rawRow.textContent = '42,' + title;
  csvRow.textContent = '42,' + field;
}

titleInput.readOnly = false;
titleInput.setAttribute('aria-describedby', 'try-title');
document.getElementById('try-title').hidden = false;
csvRow.setAttribute('aria-live', 'polite');
titleInput.addEventListener('input', showRows);
showRows();
