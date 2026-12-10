import '@fontsource-variable/source-code-pro';
import '@fontsource-variable/source-sans-3';
import 'sit-onyx/global.css';
import 'sit-onyx/style.css';
import './styles/theme.css';
import { createApp } from 'vue';
import { createOnyx } from 'sit-onyx';
import App from './App.vue';
import { registerPwa } from './composables/usePwa';

registerPwa();

const app = createApp(App);
app.use(createOnyx());
app.mount('#app');
