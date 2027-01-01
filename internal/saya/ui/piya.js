// Piya's interview: what it asks, in which order, and how the answers read.
// It draws nothing. manager.js shows the questions on the game's page.
//
// The essentials are what the one-page and concept documents in
// docs/INTERVIEW.md ask for before anything is built. The other questions are
// grouped by when those guides settle them.
const Piya = (() => {
  // Each essential is a field of the project's brief. "old" is the question
  // that asked the same before there were essentials. "one" allows a single
  // pick and "max" at most that many. "about" says what
  // an option means, for words that not everybody knows.
  const steps = [
    ["The idea", "What you would tell a friend in ten seconds.", [
      { key: "vision", label: "The game in one sentence", q: "What does the player do, in one sentence?", hint: "For example: You run a night ferry and decide which passengers to trust.", old: "0.1", big: true },
      { key: "genre", label: "Kind of game", q: "What kind of game is it?", hint: "Pick any that fit. Point at one to see what it means.", opts: "Action;Adventure;Platformer;Puzzle;Role-playing;Strategy;Simulation;Shooter;Horror;Survival;Racing;Fighting;Cards or board;Visual novel", about: {
        "Action": "Tests your reflexes. You win by reacting fast and aiming or timing well, like Devil May Cry.",
        "Adventure": "Tests your curiosity. You explore, talk and find things out, with little need to be fast, like Monkey Island. If it also needs quick hands, pick Action too.",
        "Platformer": "You run and jump from place to place without falling, like Super Mario.",
        "Puzzle": "You stop and think to find the solution, like Tetris or Portal.",
        "Role-playing": "You play a character who grows stronger and whose choices matter, like Final Fantasy.",
        "Strategy": "You plan ahead and command many units or a whole country, like Civilization.",
        "Simulation": "You run something that works like the real thing, such as a farm, a city or a plane, like The Sims.",
        "Shooter": "Most of the time you aim and shoot, like Doom.",
        "Horror": "It is meant to scare you. You often feel weak or hunted, like Resident Evil.",
        "Survival": "You gather food, tools and shelter to stay alive, like Minecraft in survival mode.",
        "Racing": "You try to be the fastest to the finish, like Mario Kart.",
        "Fighting": "Two fighters face each other in short rounds, like Street Fighter.",
        "Cards or board": "You take turns with cards, dice or pieces, like Hearthstone or chess.",
        "Visual novel": "You mostly read a story with pictures and sometimes choose what happens, like Ace Attorney.",
      } },
      { key: "goal", label: "Goal, winning and losing", q: "How does it end, and can the player lose?", opts: "Finish the story;Beat every level;Survive as long as possible;Get the best score or time;Build or collect everything;Beat other players;No ending, play freely;The player cannot lose" },
    ]],
    ["How it plays", "The part the player repeats. If this is fun, the game is fun.", [
      { key: "loop", label: "Core gameplay", q: "What does the player do over and over?", hint: "Pick three or four. Then say how one leads to the next.", opts: "Explore;Fight;Jump and climb;Solve puzzles;Talk;Sneak;Collect;Build;Craft;Manage;Drive or fly;Choose", about: {
        "Sneak": "Get past others without being seen or heard.",
        "Build": "Put things into the world, such as houses, walls or machines.",
        "Craft": "Combine materials into something new, such as wood and stone into an axe.",
        "Manage": "Divide money, time or people, and deal with what follows.",
        "Choose": "Decide something that changes what happens next.",
      }, old: "2.0" },
      { key: "view", label: "Camera", q: "How does the player see the game?", hint: "Point at one to see it.", opts: "2D from the side;2D from above;Tilted from above;3D, behind the character;3D, through their eyes;Fixed camera;Mostly text and pictures", about: {
        "2D from the side": "A flat world seen from the side. You move left, right, up and down, like Super Mario Bros.",
        "2D from above": "You look straight down, as on a map, like the first Zelda.",
        "Tilted from above": "You look down at an angle, so you see the top and the sides of things. Also called isometric, like Diablo.",
        "3D, behind the character": "The camera follows behind, so you see your character. Also called third person, like Tomb Raider.",
        "3D, through their eyes": "You see what the character sees, often only their hands. Also called first person, like Minecraft.",
        "Fixed camera": "The camera stays in one spot in each room while the character moves, like the first Resident Evil.",
        "Mostly text and pictures": "You read and pick what to do. There is little or nothing to steer.",
      }, one: true, old: "13.1" },
      { key: "controls", label: "Controls", q: "What does the player hold?", opts: "Gamepad;Keyboard and mouse;Touch screen;Only one or two buttons", old: "13.0" },
    ]],
    ["Look and feel", "What should stay true even when everything else changes.", [
      { key: "feel", label: "Feeling", q: "What should the player feel?", hint: "Pick up to three. When you are unsure later, these decide.", opts: "Tense;Powerful;Curious;Relaxed;Scared;Clever;Amused;Moved;Free;Part of a team", max: 3 },
      { key: "style", label: "World and art direction", q: "What does it look and sound like?", hint: "Point at one to see it.", opts: "Pixel art;Hand-drawn;Cartoon 3D;Simple 3D shapes;Realistic;Paper or clay;Dark;Bright and colourful;Quiet, few sounds;Strong music", about: {
        "Pixel art": "Pictures made of visible little squares, as on old consoles.",
        "Hand-drawn": "Looks drawn or painted by hand, with lines that are not perfect.",
        "Cartoon 3D": "Round, simple 3D figures with big shapes and clear colours.",
        "Simple 3D shapes": "3D made of few flat surfaces, with visible edges. Also called low poly. Quick to make.",
        "Realistic": "Light, shadow and surfaces close to a photo. The most work of all.",
        "Paper or clay": "Looks built by hand from paper, clay or cloth.",
        "Dark": "Little light and muted colours.",
        "Bright and colourful": "Lots of light and strong, cheerful colours.",
        "Quiet, few sounds": "Mostly silence, wind or footsteps, so every sound counts.",
        "Strong music": "The music leads the mood and is heard most of the time.",
      }, old: "10.0" },
      { key: "references", label: "Inspiration", q: "Which games, films or places is it close to?", hint: "Name two or three, and what to take from each. Pictures come in a moment.", old: "0.3" },
    ]],
    ["Players and limits", "Who it is for, and what you have to make it with.", [
      { key: "audience", label: "Audience", q: "Who is it for?", opts: "People new to games;Casual players;Experienced players;Children;Families;Friends playing together;People who love stories;Just me", about: {
        "Casual players": "They play now and then, in short sessions, and do not want to learn much first.",
        "Experienced players": "They play a lot, know the usual controls and like a challenge.",
      }, old: "1.0" },
      { key: "platform", label: "Platform and constraints", q: "Where does it run?", hint: "Add the engine or the weakest computer, if you know it.", opts: "Linux;Windows;Mac;Steam Deck;Web browser;Android;iPhone or iPad;Console", old: "17.0" },
      { key: "effort", label: "People and time", q: "Who makes it, and how long may it take?", opts: "Just me;Two to five people;A bigger team;A weekend;A month;A few months;A year or more;No deadline", old: "18.1" },
    ]],
    ["The first version", "Small enough to finish. It shows whether the idea is fun.", [
      { key: "scope", label: "First playable build", q: "What must the first playable version have?", hint: "If the game still works without it, leave it for later.", opts: "The main action feels good;One level or area;One kind of enemy;One puzzle;One character to talk to;A start and an end;A simple menu;Saving;Placeholder art is fine;Basic sounds", about: {
        "The main action feels good": "What the player does most, such as jumping or talking, is already fun on its own.",
        "A start and an end": "You can begin, finish and start again, even if it takes two minutes.",
        "Saving": "The game remembers where you stopped. A very short first version rarely needs it.",
        "Placeholder art is fine": "Simple boxes or borrowed pictures stand in until the real ones are made.",
      }, old: "18.0" },
      { key: "avoid", label: "Out of scope", q: "What do you leave out on purpose?", opts: "Online play;Open world;Voice acting;Crafting;Many endings;Character creator;Cutscenes;Many languages;Violence;In-game purchases", about: {
        "Open world": "One big world where the player can go anywhere at any time. A lot of work to fill.",
        "Crafting": "Combining materials into new things.",
        "Character creator": "A screen where players design their own character.",
        "Cutscenes": "Short film scenes during which the player only watches.",
        "In-game purchases": "Selling extras for real money inside the game.",
      } },
    ]],
  ];
  const essentials = steps.flatMap(([, , list], step) => list.map((x) => ({ ...x, step, opts: x.opts ? x.opts.split(";") : [] })));
  const covered = new Map(essentials.filter((x) => x.old).map((x) => [x.old, x]));

  // The number of a question is its place here, and saved answers use it. Add
  // new questions at the end of a line, never in between. After > come the
  // options; = in front of them means that only one can be picked.
  const bank = `Vision|What should the player feel in the first minute?>Curious;Safe;In danger;Strong;Lost|Describe the game in one sentence.|What makes this worth playing twice?>Different choices;Random levels;Harder modes;Secrets;Better scores;It is not|Which references matter and why?|What would make it feel like the wrong game?>Too slow;Too hard;Too much reading;Too violent;Too cute;Too much grinding
Players|Who is the primary player?|How long is a typical session?>=5 minutes;15 minutes;Half an hour;An hour;A whole evening|What experience should beginners bring?>None;They have played games before;They know this kind of game|Which habits should experts master?>Timing;Planning ahead;Knowing the map;Using every tool;Taking risks|Who might have trouble getting started?>People new to games;People new to 3D cameras;Young children;People who skip tutorials
Core loop|What does the player do most often?|What changes after one successful loop?>The player gets stronger;The world changes;The story moves on;It gets harder;New places open|What does failure cost?>=Nothing, try again;A little time;Back to the last checkpoint;Items or money;The whole run|What decisions should feel difficult?>What to spend;Whom to trust;Fight or flee;Which way to go;What to give up|When should the player take a break?>After each level;At save points;At the end of a day;At any moment
World|Where does the story begin?>At home;In the middle of danger;In a strange place;On a journey;In a town|How does the player travel?>On foot;By vehicle;On an animal;By fast travel;Through doors or portals;Level by level|Which rules define this world?>Like our world;Magic;Advanced technology;Strange physics;After a disaster|What landmarks guide exploration?>A tall building;Mountains or trees;Lights;Sounds;Signs and paths|How do places change over time?>They stay the same;Day and night;Weather or seasons;After the player's actions;As the story moves on
Story|What is the immediate objective?>Escape;Find someone;Find something;Stop a threat;Earn a living;Understand what happened|What is the central conflict?>Against a person;Against nature;Against oneself;Against a group or system;Against time;There is none|How much agency changes the ending?>=One fixed ending;Small differences;A few different endings;Everything depends on choices|How do players recover the plot after a break?>A journal;A short recap;Characters remind them;A clear next goal;The plot is simple enough|Which topics or tones should writers avoid?>Gore;Swearing;Romance;Real politics;Real religion;Jokes that break the mood
Characters|Who can the player control?>=One fixed character;One of several characters;A group;A character they make;No character|What choices shape identity?>Looks;Skills;What they say;Whom they help;None, the character is fixed|How do companions influence play?>They fight;They solve puzzles;They carry things;They only talk;There are none|What makes dialogue distinctive?>Short and dry;Funny;Poetic;Every character has their own way of speaking;There is no dialogue|How should characters develop?>Through the story;Through the player's choices;New skills;New looks;They stay as they are
Combat|What is the combat rhythm?>=Fast and constant;Short bursts with pauses;Slow and careful;Turn by turn|How does the player defend?>Dodge;Block;Parry;Take cover;Keep a distance;Heal|What signals danger?>A sound;A flash or colour;The enemy's pose;Marks on the ground;Music|What distinguishes bosses?>Several phases;One new trick;Size;Their arena;There are no bosses|How are encounters balanced?>By the number of enemies;By the mix of enemies;By the place;By the player's strength;By playtesting
Progression|What does the player unlock first?>A new move;A new tool;A new place;A new character;A cosmetic|Which upgrades change play style?>New moves;New weapons or tools;Passive bonuses;Trade-offs;None|How can builds be reset?>=At any time, for free;At certain places;At a cost;Never;There are no builds|What rewards exploration?>Items;Secrets and stories;Shortcuts;Views;New moves|How is grinding limited?>Rewards shrink;Enough comes from normal play;Nothing can be farmed;Grinding is fine
Economy|Which resources are scarce?>Money;Ammunition;Healing;Time;Space to carry;Nothing|How are prices determined?>Fixed;They rise with progress;Supply and demand;Haggling;There are no shops|What stops runaway accumulation?>Upkeep;Limited space;Expensive goals;Things wear out;Nothing needs to|Can players trade or craft?>Craft;Trade with characters;Trade with players;Neither|What happens to unused items?>Sell them;Take them apart;Store them;They are lost
Levels|Describe the tutorial space.>One safe room;The first level teaches by itself;A separate training area;Hints during play;No tutorial|What makes an area navigable?>Clear paths;Landmarks;A map;Light and colour;One way forward|What shortcuts reward mastery?>Hidden paths;Hard jumps;Doors that open from the other side;Skipping fights;None|How should optional objectives work?>Side quests;Collectibles;Time challenges;Hidden rooms;There are none|How does difficulty rise?>Step by step;In waves with calm parts;The player chooses;It adapts to the player
Art|What visual style fits the game?|What should silhouettes communicate?>Friend or enemy;What it can do;How strong it is;Its personality|Which colors indicate danger?>Red;Orange or yellow;Purple;Black;Shape instead of colour|How realistic are materials and lighting?>=Flat colours;Simple light and shadow;Stylised but rich;Close to real|What is the visual quality target?>=Simple and consistent;Like a polished small game;Like a big studio's game
Animation|How snappy is movement?>=Instant;Quick with a little weight;Heavy and slow|Which actions can be interrupted?>All of them;Everything except attacks;Only walking;None|How do characters show weight?>Slow starts and stops;Landing effects;Camera shake;Footsteps;They are light|What animation transitions matter most?>Walk to run;Run to jump;Attack to attack;Getting hit;Picking things up|What does an idle character do?>Breathe;Look around;Fidget;Talk;Nothing
Sound|Which events need audible cues?>Hits;Danger;Picking things up;Menus;Success;Footsteps|How should ambience change by area?>Every area has its own;Only indoors and outdoors;With the time of day;With danger;It stays the same|When should music fall silent?>Before danger;In sad moments;While exploring;In menus;Never|What voices and languages are needed?>No voices;Sounds instead of words;Some spoken lines;Full voice acting;One language;Several languages|What audio controls are essential?>One volume;Music and effects apart;Voices apart;Subtitles;Mono sound
Controls|Which input device comes first?|How is the camera controlled?|How should targeting work?>Aim by hand;Aim with help;Lock on;Nearest target;There is no targeting|Which inputs need remapping?>All of them;Only the keyboard;Only the gamepad;None|What actions must be possible one-handed?>Everything;Menus;Moving around;None
Interface|What must always be visible?>Health;Ammunition or energy;Map;Goal;Time or score;Nothing|Where does the player find objectives?>On the screen;In a journal;On the map;From characters;In the world itself|How should inventory be organized?>A short list;A grid;By category;A few quick slots;There is none|How do menus behave during play?>=The game pauses;Time slows down;The game goes on|What information should stay hidden?>Exact numbers;Enemy health;Secrets on the map;How choices work;Nothing
Accessibility|Which barriers must be removed?>Small text;Colour-only hints;Sound-only hints;Fast button presses;Holding buttons;Flashing lights|How are subtitles presented?>On from the start;With the speaker's name;Adjustable size;With a dark background;With sounds described|What alternatives exist for color cues?>Shapes;Patterns;Text;Sounds;Other colour sets|Which motion effects can be disabled?>Camera shake;Head bob;Motion blur;Flashes;All of them|Which difficulty assists are appropriate?>Slower speed;More health;Skipping a fight or puzzle;Aim help;Hints;None
Multiplayer|How many players join?>=One, no multiplayer;Two;Three or four;Five to sixteen;More|Who owns the world state?>The host;A server;Every player has their own;Shared on one screen|How are rewards shared?>Everyone gets the same;First come, first served;Each gets their own;They split them|What happens after a disconnect?>The game pauses;A computer takes over;The player can return;The round ends|What prevents griefing?>Only friends can join;Kick and block;No harm to team mates;Reports;Not needed
Technology|Which platforms and engine are required?|What hardware is the minimum?>An old laptop;A normal laptop;A Steam Deck;A gaming computer;A phone|What frame rate and resolution matter?>30 frames;60 frames;120 frames or more;720p;1080p;4K|How should saves and migration work?>Automatic saving;Save points;Several slots;Cloud saves;Old saves keep working;No saves|What must run offline?>Everything;Everything but multiplayer;Nothing
Production|What is the smallest playable slice?|What resources and time are available?|Which assets already exist?>None;Concept art;2D pictures;3D models;Music or sounds;Code|What can be cut first?>Extra levels;Side quests;Extra characters;Cutscenes;Voices;Extra modes|Which tools or licenses are prohibited?>Paid tools;Anything that is not open source;AI-made art;AI-made voices;Nothing
Acceptance|What proves the prototype is enjoyable?>People play again unasked;They finish it;They laugh or shout;They tell a friend;I enjoy it myself|Which failures block a release?>Crashes;Lost saves;Getting stuck;Slow parts;Missing text|What should playtesters demonstrate?>Finish the tutorial without help;Reach the end;Say what the goal is;Use the main action well|Which performance numbers must be recorded?>Frame rate;Loading time;Memory use;Size of the download|Who signs off on the build?>=Me;The team;Playtesters;Someone else`
    .split("\n").map((line) => line.split("|"));
  const topics = bank.map(([name, ...list], g) => ({
    name,
    list: list.map((text, n) => {
      const [q, opts = ""] = text.split(">"), one = opts.startsWith("=");
      return { key: g + "." + n, topic: name, q, one, opts: opts ? opts.slice(one ? 1 : 0).split(";") : [] };
    }),
  }));
  const groups = [
    ["While you prototype", "These shape what you build first. Settle them before you make a lot of content.", ["Vision", "Players", "Core loop", "Controls", "World", "Story", "Combat", "Levels", "Progression", "Multiplayer", "Technology", "Production"]],
    ["While you build the full game", "Details that are easier to decide once something is playable.", ["Characters", "Art", "Animation", "Sound", "Interface", "Accessibility", "Economy", "Acceptance"]],
  ];
  const deeper = ["Give a concrete example.", "What edge case should we handle?", "How could a playtester verify this?"];

  const decide = "You decide", skip = "Skip";
  const marks = [decide, "Ask later", skip];
  const isEssential = (key) => !key.includes(".");

  // --- reading and writing one answer

  const picks = (p, key) => p.interview.choices[key] || [];
  const mark = (p, key) => (isEssential(key) ? (picks(p, key)[0] === decide ? decide : "") : [decide, skip].includes(p.interview.answers[key]) ? p.interview.answers[key] : "");
  const text = (p, key) => (isEssential(key) ? p.brief[key] || "" : marks.includes(p.interview.answers[key]) ? "" : p.interview.answers[key] || "");
  const answered = (p, key) => Boolean(mark(p, key) || picks(p, key).length || text(p, key).trim());
  function write(p, key, value) {
    if (value.trim() && mark(p, key)) setMark(p, key, "");
    if (isEssential(key)) p.brief[key] = value;
    else if (value) p.interview.answers[key] = value;
    else delete p.interview.answers[key];
  }
  function setPicks(p, key, list) {
    if (list.length) p.interview.choices[key] = list;
    else delete p.interview.choices[key];
  }
  // A mark stands instead of an answer, so it is only offered where there are no words yet.
  function setMark(p, key, value) {
    setPicks(p, key, isEssential(key) && value ? [value] : []);
    if (!isEssential(key)) { if (value) p.interview.answers[key] = value; else delete p.interview.answers[key]; }
  }
  // pick presses or releases one option. It gives back false when no more fit.
  function pick(p, x, option) {
    if (mark(p, x.key)) setMark(p, x.key, "");
    const now = picks(p, x.key);
    if (now.includes(option)) setPicks(p, x.key, now.filter((o) => o !== option));
    else if (x.one) setPicks(p, x.key, [option]);
    else if (x.max && now.length >= x.max) return false;
    else setPicks(p, x.key, [...now, option]);
    return true;
  }
  const spoken = (p, key) => [mark(p, key) ? "" : picks(p, key).join(", "), mark(p, key) || text(p, key).trim()].filter(Boolean).join("\n");

  // --- which questions are open

  const details = (key) => deeper.map((t, k) => ({ key: key + "." + k, q: t, parent: key }));
  const hasDetails = (p, key) => details(key).some((x) => p.interview.answers[x.key]?.trim());
  // A question that the essentials ask as well is left out, unless an earlier Saya saved an answer to it.
  const questions = (p, topic) => topic.list.filter((x) => !covered.has(x.key) || answered(p, x.key) || hasDetails(p, x.key));
  const inGame = (p, topic) => !p.interview.skip.includes(topic.name);
  const count = (p, list) => ({ done: list.filter((x) => answered(p, x.key)).length, all: list.length });
  const remaining = (p) => topics.filter((t) => inGame(p, t)).flatMap((t) => questions(p, t));

  // ready gives a project, new or saved by an earlier Saya, every part that
  // the page needs. An answer that an earlier Saya kept under a question that
  // is now essential moves there, unless something else was written there.
  function ready(p) {
    p.brief ||= {};
    p.decisions ||= [];
    p.steps ||= [];
    p.sources ||= [];
    const i = (p.interview ||= {});
    i.answers ||= {};
    i.skip ||= [];
    i.choices ||= {};
    i.depth ||= "Quick";
    i.cursor ||= "";
    for (const [old, x] of covered) {
      const said = i.answers[old];
      if (!said?.trim() || said === skip || said === "Ask later" || answered(p, x.key) || hasDetails(p, old)) continue;
      delete i.answers[old];
      if (said === decide) setMark(p, x.key, decide);
      else p.brief[x.key] = said;
    }
    return p;
  }

  // --- what Developer and a local model read

  function essentialsText(p) {
    return essentials.map((x) => `## ${x.label}\n${spoken(p, x.key) || "Undecided"}`).join("\n\n");
  }
  function sourcesText(p) {
    if (!p.sources.length) return "";
    const line = (s) => `- ${s.kind === "link" ? s.url : s.name + (s.file && s.file !== s.name ? " (" + s.file + ")" : "")}${s.use ? " · " + s.use : ""}${s.note?.trim() ? ": " + s.note.trim().replace(/\s*\n\s*/g, " ") : ""}`;
    return "## Pictures and sources\n" + p.sources.map(line).join("\n");
  }
  function prompt(p) {
    const lines = topics.filter((t) => inGame(p, t)).flatMap((t) => questions(p, t).flatMap((x) => {
      if (!answered(p, x.key) || mark(p, x.key) === skip) return [];
      const more = mark(p, x.key) ? [] : details(x.key).filter((d) => text(p, d.key).trim() || mark(p, d.key) === decide).map((d) => `[${t.name}] ${x.q} ${d.q}\n${text(p, d.key).trim() || decide}`);
      return [`[${t.name}] ${x.q}\n${spoken(p, x.key)}`, ...more];
    }));
    return lines.length ? "## Piya interview\n" + lines.join("\n\n") : "";
  }
  return { steps, essentials, topics, groups, deeper, decide, skip, picks, mark, text, answered, write, setMark, pick, spoken, questions, inGame, count, remaining, details, ready, essentialsText, sourcesText, prompt };
})();
