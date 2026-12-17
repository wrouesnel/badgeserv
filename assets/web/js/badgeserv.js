// Attach listeners to get the dynamic badge generation we want

// The API's base path, which depends on the server's --prefix.
const apiBase = document.currentScript.dataset.apiBase;

async function updateBadge(type) {
    const data = new FormData(event.currentTarget);
    const value = Object.fromEntries(data.entries());
    const queryString = $.param(value);

    const imgUrl = apiBase + "/badge/" + type + "?" + queryString

    const badge = document.createElement("img");
    badge.src = imgUrl
    document.getElementById(type + "-result").replaceChildren(badge);
}

document.getElementById("static-badges")
    .addEventListener('change', async (e) => {
        updateBadge("static")
}, false);

document.getElementById("static-badges")
    .addEventListener('submit', async (e) => {
        e.preventDefault(); updateBadge("static")
    }, false);

document.getElementById("dynamic-badges").
    addEventListener('change', async (e) => {
        updateBadge("dynamic");
}, false);

document.getElementById("dynamic-badges").
    addEventListener('submit', async (e) => {
        e.preventDefault(); updateBadge("dynamic");
}, false);