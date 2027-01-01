// Small drawings for the answers of the game interview, shown when the user
// points at one. They are our own, made of a few shapes, and take the
// colours of the window: a is the accent, s is soft, l is a line, i is ink.
const Sketches = (() => {
  const box = (x, y, w, h, c, r = 0) => `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${r}" class="${c}"/>`;
  const dot = (x, y, r, c) => `<circle cx="${x}" cy="${y}" r="${r}" class="${c}"/>`;
  const shape = (points, c) => `<polygon points="${points}" class="${c}"/>`;
  const line = (d, c, w = 3, dash = "") => `<path d="${d}" class="line ${c}" stroke-width="${w}" ${dash ? `stroke-dasharray="${dash}"` : ""}/>`;
  const own = (tag, color) => tag.replace(/class="[^"]*"/, `fill="${color}"`); // a colour of its own, for the art styles
  // A figure that stands with its feet at y.
  const man = (x, y, c, k = 1) => dot(x, y - 32 * k, 7 * k, c) + box(x - 7 * k, y - 23 * k, 14 * k, 23 * k, c, 5 * k);
  const ground = (y = 82) => box(0, y, 200, 100 - y, "l");
  const grid = (x, y, k, rows, c) => rows.map((row, n) => [...row].map((v, m) => (v === "." ? "" : box(x + m * k, y + n * k, k - 1, k - 1, c[v] || c, 1))).join("")).join("");
  const tile = (x, y, c) => shape(`${x},${y} ${x + 28},${y + 14} ${x},${y + 28} ${x - 28},${y + 14}`, c);
  const hills = (sky, far, near, sun) => own(box(0, 0, 200, 100, ""), sky) + own(dot(150, 28, 13, ""), sun) + own(shape("0,70 50,34 96,70 140,44 200,74 200,100 0,100", ""), far) + own(shape("0,84 70,66 140,86 200,72 200,100 0,100", ""), near);

  const art = {
    // kinds of game
    "Action": () => ground() + man(62, 72, "a") + line("M74 54 L104 30", "i", 4) + line("M84 20 A44 44 0 0 1 116 62", "a", 3) + line("M20 44 H40 M14 56 H38 M22 68 H42", "s") + man(146, 82, "s", 1.5),
    "Adventure": () => shape("0,82 46,40 92,82", "l") + shape("60,82 128,26 200,82", "l") + ground() + man(30, 82, "a") + line("M46 90 C80 70 110 96 142 74", "a", 3, "2 7") + line("M150 62 l14 14 M164 62 l-14 14", "i", 4) + line("M88 82 V52", "s", 4) + shape("78,46 104,46 112,53 104,60 78,60", "s"),
    "Platformer": () => box(0, 84, 64, 16, "l", 3) + box(84, 62, 46, 10, "l", 3) + box(148, 38, 52, 10, "l", 3) + man(34, 84, "s") + line("M44 44 Q72 8 100 24", "a", 3, "2 7") + man(108, 62, "a") + dot(174, 24, 7, "a"),
    "Puzzle": () => grid(58, 66, 14, ["ss..ss", "ss.sss"], { s: "s" }) + grid(86, 14, 14, ["aa", "a."], { a: "a" }) + line("M100 46 V58 M94 53 L100 59 L106 53", "i", 3),
    "Role-playing": () => ground() + man(40, 82, "s", 0.8) + man(88, 82, "s", 1.15) + man(146, 82, "a", 1.6) + line("M170 76 V30 M162 62 H178", "i", 4) + line("M52 34 L100 18 M90 15 L101 18 L95 27", "a", 3),
    "Strategy": () => [0, 1, 2, 3, 4, 5].map((n) => [0, 1, 2].map((m) => box(22 + n * 27, 10 + m * 27, 25, 25, "l", 2)).join("")).join("") + dot(34, 22, 7, "a") + dot(34, 49, 7, "a") + dot(61, 49, 7, "a") + dot(142, 49, 7, "s") + dot(169, 76, 7, "s") + line("M164 32 V13", "i", 3) + shape("165,12 180,18 165,24", "s") + line("M72 49 H124 M116 43 L124 49 L116 55", "a", 3),
    "Simulation": () => dot(172, 20, 9, "a") + ground(64) + box(24, 38, 40, 28, "s") + shape("18,40 44,18 70,40", "i") + box(39, 50, 10, 16, "l") + [90, 112, 134, 156, 178].map((x) => line(`M${x} 70 V60 M${x} 92 V82`, "a", 3) + dot(x, 58, 5, "a") + dot(x, 80, 5, "a")).join(""),
    "Shooter": () => ground() + man(100, 82, "s", 1.5) + `<circle cx="100" cy="42" r="26" class="line a" stroke-width="3"/>` + line("M100 6 V28 M100 56 V78 M64 42 H86 M114 42 H136", "a", 3),
    "Horror": () => own(box(0, 0, 200, 100, ""), "#0d0b10") + own(shape("46,58 128,26 128,94", ""), "#6b5a2c") + own(dot(40, 46, 6, ""), "#d9ab62") + own(box(34, 54, 12, 24, "", 4), "#d9ab62") + own(dot(160, 40, 4, ""), "#f08a7e") + own(dot(176, 40, 4, ""), "#f08a7e"),
    "Survival": () => ground() + shape("18,82 52,36 86,82", "s") + shape("42,82 52,58 62,82", "l") + line("M102 84 L126 76 M102 76 L126 84", "i", 4) + shape("104,76 114,48 124,76", "a") + line("M164 82 V58", "s", 6) + shape("144,62 164,20 184,62", "s"),
    "Racing": () => box(0, 40, 200, 56, "l") + line("M0 68 H200", "s", 2, "12 10") + [[96, 46, "a"], [40, 74, "s"]].map(([x, y, c]) => box(x, y, 44, 14, c, 5) + box(x + 11, y - 7, 20, 10, c, 4) + dot(x + 10, y + 14, 5, "i") + dot(x + 34, y + 14, 5, "i")).join("") + line("M166 40 V6", "i", 3) + grid(168, 6, 7, ["i.i", ".i.", "i.i"], { i: "i" }),
    "Fighting": () => box(14, 10, 76, 9, "l", 3) + box(14, 10, 58, 9, "a", 3) + box(110, 10, 76, 9, "l", 3) + box(146, 10, 40, 9, "s", 3) + ground() + man(70, 82, "a", 1.25) + man(132, 82, "s", 1.25) + line("M78 60 L108 56", "a", 6) + line("M112 42 l6 -6 M117 54 h9 M112 66 l6 6", "i", 3),
    "Cards or board": () => `<g transform="rotate(-14 60 60)">${box(40, 22, 40, 58, "l", 5)}</g>` + box(66, 18, 40, 60, "s", 5) + `<g transform="rotate(14 112 60)">${box(92, 20, 40, 58, "a", 5)}${dot(112, 49, 8, "i")}</g>` + box(150, 50, 32, 32, "i", 6) + [[158, 58], [174, 58], [166, 66], [158, 74], [174, 74]].map(([x, y]) => dot(x, y, 2.6, "a")).join(""),
    "Visual novel": () => dot(56, 30, 15, "a") + box(32, 47, 48, 40, "a", 16) + box(110, 12, 70, 13, "l", 4) + box(110, 30, 70, 13, "l", 4) + box(10, 64, 180, 30, "i", 5) + line("M20 74 H150 M20 84 H110", "l", 3),
    // cameras
    "2D from the side": () => box(0, 82, 200, 18, "l") + box(110, 54, 52, 9, "l", 2) + man(50, 82, "a") + shape("176,82 186,62 196,82", "s") + dot(136, 42, 6, "s") + line("M68 62 H92 M85 56 L92 62 L85 68", "i"),
    "2D from above": () => line("M20 8 H180 V92 H116 M84 92 H20 V8 M96 8 V46 M96 46 H60", "s", 6) + dot(128, 54, 9, "a") + box(36, 20, 30, 18, "l", 3) + dot(51, 29, 5, "s") + box(150, 20, 18, 30, "l", 3),
    "Tilted from above": () => [[100, 8], [72, 22], [128, 22], [44, 36], [100, 36], [156, 36], [72, 50], [128, 50], [100, 64]].map(([x, y]) => tile(x, y, "l")).join("") + shape("128,8 156,22 128,36 100,22", "s") + shape("100,22 128,36 128,56 100,42", "i") + shape("156,22 128,36 128,56 156,42", "l") + man(74, 62, "a", 0.8),
    "3D, behind the character": () => shape("84,30 116,30 200,100 0,100", "l") + line("M100 32 V42 M100 50 V62", "s") + box(18, 24, 26, 40, "s", 2) + box(158, 24, 26, 40, "s", 2) + man(100, 104, "a", 1.5),
    "3D, through their eyes": () => box(74, 30, 52, 40, "s") + shape("0,0 74,30 74,70 0,100", "l") + shape("200,0 126,30 126,70 200,100", "l") + line("M100 43 V57 M93 50 H107", "i", 2) + shape("38,100 62,74 74,80 66,100", "a") + shape("162,100 138,74 126,80 134,100", "a"),
    "Fixed camera": () => shape("38,30 176,54 176,96 96,96", "l") + box(14, 14, 28, 18, "i", 3) + shape("42,18 52,13 52,33 42,28", "i") + man(134, 88, "a") + line("M28 32 V46", "s", 4),
    "Mostly text and pictures": () => box(20, 12, 62, 50, "l", 3) + shape("24,58 44,32 58,48 66,40 78,58", "s") + dot(66, 25, 5, "a") + line("M96 18 H180 M96 32 H172 M96 46 H180 M96 60 H148", "s") + box(20, 74, 74, 15, "a", 5) + box(104, 74, 74, 15, "l", 5),
    // art styles
    "Pixel art": () => grid(68, 6, 8, ["..aaaa..", ".aaaaaa.", ".flfflf.", ".ffffff.", "..ssss..", ".ssssss.", "f.ssss.f", "..llll..", "..l..l..", ".ss..ss."], { a: "a", s: "s", l: "l", f: "i" }),
    "Hand-drawn": () => line("M10 84 C50 79 90 88 190 82", "s") + line("M50 82 C48 64 51 56 49 46 C66 45 88 48 105 45 C104 60 107 70 105 83", "i") + line("M40 50 C56 36 66 24 78 15 C90 27 102 36 116 49", "i") + line("M70 82 C71 74 69 68 71 62 C76 61 80 62 85 61 C86 68 84 76 85 82", "a") + line("M150 82 C148 70 152 62 150 52 M150 54 C132 50 138 26 150 28 C166 24 170 50 150 54", "a"),
    "Cartoon 3D": () => ground() + `<ellipse cx="100" cy="84" rx="40" ry="6" class="s"/>` + dot(100, 48, 34, "a") + `<ellipse cx="88" cy="28" rx="12" ry="6" fill="#fff" opacity=".45"/>` + own(dot(88, 46, 9, ""), "#fff") + own(dot(114, 46, 9, ""), "#fff") + own(dot(90, 47, 4, ""), "#211d26") + own(dot(116, 47, 4, ""), "#211d26") + `<path d="M88 64 Q101 74 114 64" fill="none" stroke="#211d26" stroke-width="3" stroke-linecap="round"/>`,
    "Simple 3D shapes": () => own(shape("20,88 78,18 84,88", ""), "#8f8799") + own(shape("78,18 84,88 130,88", ""), "#5f5869") + own(shape("78,18 64,35 80,42 90,37", ""), "#efeaf3") + own(shape("150,40 130,76 152,82", ""), "#6fa37f") + own(shape("150,40 152,82 174,74", ""), "#457556") + own(shape("148,80 156,80 156,90 148,90", ""), "#7a5a3a") + line("M10 90 H190", "s", 2),
    "Realistic": () => `<defs><radialGradient id="sk-r" cx=".35" cy=".3" r=".8"><stop offset="0" stop-color="#fff3dc"/><stop offset=".3" stop-color="#d9a45c"/><stop offset=".75" stop-color="#6a3f1a"/><stop offset="1" stop-color="#3b2210"/></radialGradient><linearGradient id="sk-s" x2="0" y2="1"><stop offset="0" stop-color="#3a4150"/><stop offset=".62" stop-color="#8b93a3"/><stop offset=".63" stop-color="#57504a"/><stop offset="1" stop-color="#2c2724"/></linearGradient><filter id="sk-b"><feGaussianBlur stdDeviation="4"/></filter></defs><rect width="200" height="100" fill="url(#sk-s)"/><ellipse cx="118" cy="82" rx="46" ry="7" fill="#000" opacity=".55" filter="url(#sk-b)"/><circle cx="98" cy="50" r="33" fill="url(#sk-r)"/>`,
    "Paper or clay": () => own(box(0, 0, 200, 100, ""), "#bcd3d6") + [["0,50 40,38 90,52 150,34 200,48 200,100 0,100", "#8fb3a0"], ["0,68 60,54 120,72 200,58 200,100 0,100", "#5f8f78"], ["0,84 80,74 150,88 200,80 200,100 0,100", "#3c6a56"]].map(([p, c]) => `<polygon points="${p}" fill="#000" opacity=".22" transform="translate(2 -3)"/>` + own(shape(p, ""), c)).join("") + own(dot(44, 22, 11, ""), "#f2e2b5"),
    "Dark": () => hills("#14121c", "#262233", "#0c0a11", "#8d86a3"),
    "Bright and colourful": () => hills("#8fd3f4", "#f48fb1", "#66bb6a", "#ffd54f"),
    "Quiet, few sounds": () => line("M10 50 H70 C76 50 76 42 82 42 S88 58 94 58 S100 50 106 50 H190", "s"),
    "Strong music": () => [22, 44, 70, 52, 84, 60, 36, 74, 48, 28].map((h, n) => box(14 + n * 17, 50 - h / 2, 10, h, n % 3 ? "s" : "a", 4)).join(""),
  };

  // --- for the later questions, by the question's number

  const bar = (x, y, w, full, rest = "l") => box(x, y, w, 9, rest, 4) + box(x, y, w * full, 9, "a", 4);
  const screen = (inside) => box(10, 6, 180, 88, "l", 6) + inside; // the game's own screen
  const words = (x, y, list, c = "i") => list.map((w, n) => box(x, y + n * 10, w, 5, c, 2)).join("");
  const beats = (list) => line("M10 84 H190", "s", 2) + list.map(([x, h, c]) => box(x, 82 - h, 9, h, c || "a", 3)).join("");
  const graph = (d, more = "") => line("M22 10 V86 H190", "s", 2) + line(d, "a", 4) + more;
  const tree = (...paths) => dot(26, 50, 8, "s") + paths.join("");
  const end = (y, c = "a") => dot(174, y, 9, c);
  const foe = (x, y, c = "s", k = 1.2) => man(x, y, c, k);
  const speech = (x, y, w, c) => box(x, y, w, 18, c, 6) + shape(`${x + 8},${y + 16} ${x + 20},${y + 16} ${x + 10},${y + 26}`, c);
  const aim = (x, y, r, c = "a") => `<circle cx="${x}" cy="${y}" r="${r}" class="line ${c}" stroke-width="3"/>` + line(`M${x} ${y - r - 6} V${y - r + 5} M${x} ${y + r - 5} V${y + r + 6} M${x - r - 6} ${y} H${x - r + 5} M${x + r - 5} ${y} H${x + r + 6}`, c);
  const four = (f) => [0, 1, 2, 3].map((n) => f(22 + n * 42, n)).join("");
  const caption = (more) => own(box(10, 6, 180, 88, "", 6), "#6f8fa8") + own(shape("10,70 70,34 120,66 160,44 190,64 190,94 10,94", ""), "#49657c") + more;
  const ball = (colors) => `<circle cx="100" cy="48" r="34" fill="${colors}"/>`;

  const later = {
    "4.2/One fixed ending": () => tree(line("M36 50 H160", "s"), end(50)),
    "4.2/Small differences": () => tree(line("M36 50 H130 M130 50 L164 38 M130 50 L164 62", "s"), dot(174, 36, 8, "a"), dot(174, 64, 8, "a")),
    "4.2/A few different endings": () => tree(line("M36 50 H80 M80 50 L162 18 M80 50 H162 M80 50 L162 82", "s"), end(16), end(50, "i"), end(84, "s")),
    "4.2/Everything depends on choices": () => tree(line("M34 48 L78 28 M34 52 L78 72 M84 28 L126 14 M84 28 L126 40 M84 72 L126 60 M84 72 L126 86 M132 14 L170 8 M132 14 L170 22 M132 40 L170 34 M132 40 L170 47 M132 60 L170 60 M132 86 L170 74 M132 86 L170 92", "s", 2), ...[8, 22, 34, 47, 60, 74, 92].map((y, n) => dot(176, y, 5, n % 2 ? "i" : "a"))),
    "6.0/Fast and constant": () => beats([...Array(13)].map((_, n) => [16 + n * 13, 44 + ((n * 17) % 24)])),
    "6.0/Short bursts with pauses": () => beats([16, 29, 42, 90, 103, 116, 164, 177].map((x, n) => [x, 46 + ((n * 13) % 22)])),
    "6.0/Slow and careful": () => beats([[30, 60], [92, 66], [154, 58]]),
    "6.0/Turn by turn": () => beats([[24, 54, "a"], [50, 54, "s"], [76, 54, "a"], [102, 54, "s"], [128, 54, "a"], [154, 54, "s"]]),
    "6.1/Dodge": () => ground() + foe(140, 82) + line("M128 52 L92 60", "s", 5) + `<g opacity=".3">${man(88, 82, "a")}</g>` + man(40, 82, "a") + line("M76 88 H54 M61 82 L54 88 L61 94", "i"),
    "6.1/Block": () => ground() + foe(140, 82) + line("M130 54 L100 56", "s", 5) + man(66, 82, "a") + box(82, 42, 9, 36, "i", 4),
    "6.1/Parry": () => ground() + foe(144, 82) + man(60, 82, "a") + line("M70 60 L104 38", "i", 4) + line("M134 54 L112 20", "s", 5) + line("M100 24 l-6 -8 M110 34 l12 2 M96 38 l-12 -4", "a"),
    "6.1/Take cover": () => ground() + man(50, 82, "a", 0.85) + box(68, 42, 24, 40, "s", 3) + foe(166, 82) + line("M152 56 H98", "s", 3, "3 7"),
    "6.1/Keep a distance": () => ground() + man(26, 82, "a") + foe(174, 82) + line("M40 60 H142 M134 54 L142 60 L134 66", "i", 2, "") + line("M34 92 H166", "a", 2, "3 6"),
    "6.1/Heal": () => ground() + man(70, 82, "a", 1.2) + bar(112, 30, 70, 0.75) + line("M147 50 V74 M135 62 H159", "i", 6),
    "6.2/A sound": () => ground() + foe(140, 82) + man(44, 82, "a") + line("M122 38 C114 44 114 50 122 56 M110 32 C98 42 98 54 110 64 M98 26 C82 40 82 56 98 72", "a"),
    "6.2/A flash or colour": () => ground() + man(44, 82, "a") + own(foe(140, 82), "#f08a7e") + line("M140 30 V18 M164 42 L174 34 M116 42 L106 34", "i"),
    "6.2/The enemy's pose": () => ground() + man(44, 82, "a") + foe(140, 82) + line("M132 52 L116 20", "s", 7) + line("M116 20 L134 8", "i", 4),
    "6.2/Marks on the ground": () => ground(60) + `<ellipse cx="110" cy="80" rx="44" ry="13" class="line a" stroke-width="3" stroke-dasharray="6 5"/>` + man(96, 82, "i") + man(174, 62, "s", 1.1) + line("M150 30 Q128 20 114 52 M107 44 L113 54 L122 47", "s"),
    "6.2/Music": () => line("M10 44 H100", "s", 2) + line("M10 60 H100", "s", 2) + dot(34, 60, 6, "s") + line("M40 60 V34", "s") + dot(74, 52, 6, "s") + line("M80 52 V26", "s") + [30, 56, 74, 50, 80, 44].map((h, n) => box(112 + n * 13, 50 - h / 2, 8, h, "a", 3)).join(""),
    "9.1/Clear paths": () => box(0, 0, 200, 100, "l") + line("M20 96 C40 50 90 80 110 50 S160 30 180 6", "a", 14) + [[40, 30], [70, 24], [150, 74], [176, 60], [110, 84]].map(([x, y]) => dot(x, y, 9, "s")).join(""),
    "9.1/Landmarks": () => shape("0,82 60,50 110,82", "l") + ground() + shape("142,82 150,14 158,82", "a") + dot(150, 12, 6, "i") + man(34, 82, "s") + line("M46 52 L134 20", "i", 2, "4 6"),
    "9.1/A map": () => box(26, 12, 148, 76, "l", 4) + line("M75 12 V88 M125 12 V88", "s", 2) + line("M42 70 C66 40 96 76 116 50 S146 36 152 30", "a", 3, "3 6") + dot(42, 70, 5, "i") + line("M146 22 l14 14 M160 22 l-14 14", "i"),
    "9.1/Light and colour": () => own(box(0, 0, 200, 100, ""), "#141118") + own(box(20, 30, 30, 54, "", 3), "#2a2532") + own(box(150, 30, 30, 54, "", 3), "#2a2532") + own(shape("84,84 116,84 146,100 54,100", ""), "#6b5a2c") + own(box(84, 26, 32, 58, "", 3), "#ffcf70"),
    "9.1/One way forward": () => box(0, 20, 200, 12, "s") + box(0, 74, 200, 12, "s") + man(40, 74, "a") + line("M66 54 H164 M152 44 L164 54 L152 64", "i", 4),
    "9.2/Hidden paths": () => line("M20 80 H180 V20", "s", 8) + line("M26 74 L172 22", "a", 3, "4 7") + dot(20, 80, 8, "i") + dot(180, 16, 8, "i"),
    "9.2/Hard jumps": () => box(0, 60, 56, 40, "l", 3) + box(144, 60, 56, 40, "l", 3) + box(92, 46, 14, 7, "s", 2) + line("M44 52 Q70 10 98 40 Q124 8 154 52", "a", 3, "3 7") + man(30, 60, "i", 0.9),
    "9.2/Doors that open from the other side": () => box(92, 8, 12, 24, "s") + box(92, 78, 12, 16, "s") + box(94, 32, 8, 46, "a", 2) + line("M34 80 C34 10 82 2 98 2 S168 10 168 40", "s", 2, "4 6") + man(152, 84, "i") + line("M136 62 H112 M120 55 L112 62 L120 69", "i"),
    "9.2/Skipping fights": () => ground() + foe(92, 76) + foe(122, 76) + man(28, 82, "a", 0.8) + line("M40 92 H168 M158 86 L168 92 L158 98", "a", 3, ""),
    "9.4/Step by step": () => graph("M26 80 H58 V62 H92 V44 H126 V28 H160 V16 H186"),
    "9.4/In waves with calm parts": () => graph("M26 80 C44 30 56 46 66 66 S92 22 106 52 S140 6 152 38 S176 14 186 12"),
    "9.4/The player chooses": () => graph("M26 78 L186 64", line("M26 74 L186 42", "i", 4) + line("M26 70 L186 14", "s", 4)),
    "9.4/It adapts to the player": () => graph("M26 62 C50 62 60 42 84 46 S120 66 140 52 S170 30 186 34", line("M26 70 C50 70 60 50 84 54 S120 74 140 60 S170 38 186 42", "i", 2, "4 5")),
    "10.1/Friend or enemy": () => ground() + dot(60, 46, 20, "i") + box(44, 52, 32, 30, "i", 12) + shape("140,10 152,40 180,34 162,58 172,82 108,82 118,58 100,34 128,40", "i"),
    "10.1/What it can do": () => shape("52,40 8,18 24,54 48,60", "i") + shape("60,40 104,18 88,54 64,60", "i") + dot(56, 34, 9, "i") + box(48, 40, 16, 32, "i", 7) + dot(144, 28, 10, "i") + box(128, 38, 32, 34, "i", 8) + dot(120, 62, 13, "i") + dot(168, 62, 13, "i") + box(132, 68, 9, 22, "i") + box(148, 68, 9, 22, "i"),
    "10.1/How strong it is": () => ground() + man(34, 82, "i", 0.7) + man(82, 82, "i", 1.2) + man(146, 82, "i", 1.9) + shape("122,44 112,24 132,38", "i") + shape("170,44 180,24 160,38", "i"),
    "10.1/Its personality": () => ground() + man(44, 82, "i", 1.2) + line("M38 60 L26 68 L38 74 M50 60 L62 68 L50 74", "i", 5) + `<g transform="rotate(16 104 82)">${man(104, 82, "i")}</g>` + man(158, 82, "i", 1.2) + line("M152 58 L134 32 M164 58 L182 32", "i", 6),
    "10.3/Flat colours": () => own(ball("#d98b4a"), "#d98b4a"),
    "10.3/Simple light and shadow": () => ball("#d98b4a") + `<path d="M118 19 A34 34 0 0 1 82 77 A40 40 0 0 0 118 19" fill="#8a4f22"/>`,
    "10.3/Stylised but rich": () => `<defs><linearGradient id="sk-t" x1=".2" y1="0" x2=".8" y2="1"><stop offset="0" stop-color="#ffc27a"/><stop offset=".55" stop-color="#d9743c"/><stop offset="1" stop-color="#7a3460"/></linearGradient></defs>${ball("url(#sk-t)")}<ellipse cx="88" cy="28" rx="13" ry="7" fill="#fff" opacity=".7"/><path d="M76 72 A34 34 0 0 0 130 64" fill="none" stroke="#ffb0d0" stroke-width="3" opacity=".7"/>`,
    "10.3/Close to real": () => art["Realistic"](),
    "11.0/Instant": () => graph("M26 84 H56 V22 H140 V84 H186"),
    "11.0/Quick with a little weight": () => graph("M26 84 H52 C62 84 62 22 78 22 H128 C144 22 146 84 160 84 H186"),
    "11.0/Heavy and slow": () => graph("M26 84 H40 C76 84 86 30 112 24 C140 30 150 84 184 84"),
    "13.2/Aim by hand": () => ground() + foe(140, 82) + aim(84, 36, 14) + line("M104 38 C112 40 116 44 120 48", "i", 2, "3 5"),
    "13.2/Aim with help": () => ground() + foe(140, 82) + `<circle cx="140" cy="54" r="34" class="line s" stroke-width="2" stroke-dasharray="4 5"/>` + aim(96, 42, 12) + line("M114 46 L126 50 M119 42 L127 50 L117 54", "i"),
    "13.2/Lock on": () => ground() + foe(140, 82) + man(36, 82, "a") + aim(140, 54, 20) + line("M50 56 H110", "a", 2, "4 6"),
    "13.2/Nearest target": () => ground() + man(36, 82, "a") + foe(96, 82) + foe(140, 82, "l") + foe(178, 82, "l") + aim(96, 54, 18),
    "14.0/Health": () => screen(dot(28, 20, 6, "a") + bar(40, 16, 70, 0.7, "s") + man(100, 88, "s")),
    "14.0/Ammunition or energy": () => screen([0, 1, 2, 3, 4, 5].map((n) => box(112 + n * 12, 74, 7, 14, n < 4 ? "a" : "s", 3)).join("") + man(100, 88, "s")),
    "14.0/Map": () => screen(dot(164, 30, 19, "s") + dot(164, 30, 4, "a") + line("M152 22 L176 22 M170 40 L170 30", "i", 2) + man(100, 88, "s")),
    "14.0/Goal": () => screen(box(22, 15, 9, 9, "a", 2) + words(36, 17, [66]) + man(100, 88, "s")),
    "14.0/Time or score": () => screen(`<text x="100" y="32" text-anchor="middle" font-size="20" font-weight="700" class="a">02:47</text>` + man(100, 88, "s")),
    "14.0/Nothing": () => screen(man(100, 88, "s")),
    "14.1/On the screen": () => screen(box(20, 14, 84, 20, "a", 4) + words(28, 22, [66]) + man(140, 88, "s")),
    "14.1/In a journal": () => box(36, 10, 62, 80, "s", 4) + box(102, 10, 62, 80, "s", 4) + words(44, 22, [44, 36, 42]) + box(110, 20, 8, 8, "a", 2) + words(122, 22, [34]) + box(110, 36, 8, 8, "a", 2) + words(122, 38, [28]),
    "14.1/On the map": () => art["Strategy"]().replace(/<circle[^>]*>|<path[^>]*>|<polygon[^>]*>/g, "") + dot(128, 36, 13, "a") + shape("117,42 139,42 128,64", "a") + dot(128, 36, 5, "i") + dot(48, 74, 6, "i"),
    "14.1/From characters": () => ground() + man(44, 82, "a") + man(110, 82, "s") + speech(112, 12, 68, "i") + words(122, 18, [46], "l"),
    "14.1/In the world itself": () => shape("60,82 130,34 200,82", "l") + ground() + man(30, 82, "a") + line("M130 34 C120 26 140 20 130 12 C122 6 134 2 132 0", "s", 6) + line("M46 58 L112 30", "i", 2, "4 6"),
    "14.2/A short list": () => [0, 1, 2, 3].map((n) => box(46, 10 + n * 21, 14, 14, n ? "s" : "a", 3) + words(70, 14 + n * 21, [[74, 56, 82, 48][n]], n ? "s" : "i")).join(""),
    "14.2/A grid": () => [0, 1, 2, 3, 4, 5].map((n) => [0, 1, 2].map((m) => box(28 + n * 24, 12 + m * 26, 22, 24, "l", 2)).join("")).join("") + box(30, 14, 18, 46, "a", 3) + box(54, 14, 42, 20, "s", 3) + box(102, 40, 42, 46, "i", 3),
    "14.2/By category": () => [0, 1, 2].map((n) => box(30 + n * 48, 10, 44, 18, n ? "l" : "a", 4)).join("") + box(30, 28, 140, 60, "l", 3) + [0, 1, 2, 3].map((n) => box(40 + n * 32, 42, 22, 30, "s", 3)).join(""),
    "14.2/A few quick slots": () => screen(four((x, n) => box(x + 1, 58, 30, 28, n ? "s" : "a", 4) + dot(x + 16, 72, 6, n ? "l" : "i"))),
    "15.1/On from the start": () => caption(box(40, 72, 120, 15, "", 4).replace('class=""', 'fill="#000" opacity=".6"') + own(words(52, 77, [96]), "#fff")),
    "15.1/With the speaker's name": () => caption(`<text x="100" y="82" text-anchor="middle" font-size="13" fill="#fff"><tspan fill="#ffcf70" font-weight="700">Mara: </tspan>Wait for me!</text>`),
    "15.1/Adjustable size": () => caption(`<g fill="#fff" font-weight="700"><text x="36" y="82" font-size="14">Aa</text><text x="74" y="82" font-size="26">Aa</text><text x="122" y="82" font-size="42">Aa</text></g>`),
    "15.1/With a dark background": () => own(box(10, 6, 180, 88, "", 6), "#eef3f7") + `<rect x="30" y="64" width="140" height="24" rx="4" fill="#111"/><text x="100" y="81" text-anchor="middle" font-size="13" fill="#fff">Wait for me!</text>`,
    "15.1/With sounds described": () => caption(`<text x="100" y="82" text-anchor="middle" font-size="13" font-style="italic" fill="#fff">[door creaks]</text>`),
    "15.2/Shapes": () => dot(40, 50, 18, "a") + box(84, 32, 34, 36, "s", 2) + shape("160,30 182,68 138,68", "i"),
    "15.2/Patterns": () => box(14, 22, 52, 56, "s", 4) + line("M20 72 L60 28 M20 50 L40 28 M40 72 L60 50", "i") + box(74, 22, 52, 56, "s", 4) + [[88, 38], [112, 38], [88, 62], [112, 62], [100, 50]].map(([x, y]) => dot(x, y, 4, "i")).join("") + box(134, 22, 52, 56, "s", 4),
    "15.2/Text": () => dot(52, 32, 13, "a") + `<g font-size="18" font-weight="700" class="i"><text x="76" y="38">Poison</text><text x="76" y="76">Water</text></g>` + dot(52, 70, 13, "s"),
    "15.2/Other colour sets": () => own(dot(40, 30, 14, ""), "#d9534f") + own(dot(80, 30, 14, ""), "#4f9d5b") + line("M60 52 V62 M54 57 L60 64 L66 57", "i") + own(dot(40, 80, 14, ""), "#e69f00") + own(dot(80, 80, 14, ""), "#0072b2"),
    "15.3/Camera shake": () => `<g opacity=".35">${line("M22 16 H170 V80 H22 Z", "s")}</g>` + line("M34 24 H182 V90 H34 Z", "i") + man(108, 84, "a"),
    "15.3/Head bob": () => line("M14 56 C28 24 42 24 56 56 S84 88 98 56 S126 24 140 56 S168 88 184 56", "a", 4) + line("M14 56 H184", "s", 2, "4 6"),
    "15.3/Motion blur": () => [0.15, 0.25, 0.4, 1].map((o, n) => `<g opacity="${o}">${man(50 + n * 24, 84, "a", 1.5)}</g>`).join("") + line("M10 40 H34 M6 56 H30 M12 72 H36", "s"),
    "15.3/Flashes": () => shape("100,4 110,34 140,18 126,46 166,50 126,58 140,84 110,68 100,98 90,68 60,84 74,58 34,50 74,46 60,18 90,34", "a") + dot(100, 50, 16, "i"),
    "16.1/The host": () => line("M100 50 L36 24 M100 50 L36 78 M100 50 L166 50", "s") + box(82, 34, 36, 28, "a", 4) + [[22, 14], [22, 68], [152, 40]].map(([x, y]) => box(x, y, 28, 20, "s", 3)).join("") + shape("88,30 88,18 94,24 100,15 106,24 112,18 112,30", "i"),
    "16.1/A server": () => line("M100 46 L34 84 M100 46 L100 84 M100 46 L166 84", "s") + box(80, 6, 40, 46, "a", 4) + line("M88 18 H112 M88 30 H112 M88 42 H112", "i") + [20, 86, 152].map((x) => box(x, 74, 28, 20, "s", 3)).join(""),
    "16.1/Every player has their own": () => [36, 100, 164].map((x, n) => `<circle cx="${x}" cy="48" r="26" class="line s" stroke-width="3"/>` + man(x, 66, n ? "i" : "a", 0.9)).join(""),
    "16.1/Shared on one screen": () => box(50, 6, 100, 54, "s", 4) + line("M100 6 V60", "l") + dot(76, 34, 7, "a") + dot(124, 34, 7, "i") + man(74, 104, "a") + man(126, 104, "i"),
  };
  // Kinds of game, cameras and art styles go by the answer alone, because no two share a name.
  const byName = ["genre", "view", "style"];
  const find = (key, answer) => (byName.includes(key) ? art[answer] : Object.hasOwn(later, key + "/" + answer) ? later[key + "/" + answer] : null);
  return { names: [...Object.keys(art).map((n) => "/" + n), ...Object.keys(later)],
    svg(key, answer) { const f = find(key, answer); return f ? `<svg viewBox="0 0 200 100" aria-hidden="true">${f()}</svg>` : ""; } };
})();
