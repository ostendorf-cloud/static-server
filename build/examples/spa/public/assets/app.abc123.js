// The settings file sits next to the assets folder, below any base path.
const response = await fetch(new URL("../config.json", import.meta.url));
const config = await response.json();
document.getElementById("api").textContent = "API: " + config.api_url;
