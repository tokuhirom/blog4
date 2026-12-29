import { render } from 'preact';
import { App } from './app.jsx';

const mountEl = document.getElementById('entry-list-app');
const initialList = JSON.parse(document.getElementById('entry-list-data').textContent);
render(<App initialList={initialList} />, mountEl);
