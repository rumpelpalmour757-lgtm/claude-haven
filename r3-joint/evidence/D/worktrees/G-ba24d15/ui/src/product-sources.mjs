// All desktop catalogs use the same source keys. Reuse those and the extra
// mobile keys so that arbitrary backend strings and user content stay intact.
import desktop from "./locales/ru.json" with { type: "json" };
import mobile from "./mobile-cli/ru.json" with { type: "json" };

export default Object.keys({ ...desktop, ...mobile }).filter(key => key.includes("Cage"));
