import { useState } from "react";
import "./styles.css";

export default function App() {
  const [query, setQuery] = useState("");
  const items = ["Dashboard", "Projects", "Billing", "Settings"];
  const visible = items.filter((i) => i.toLowerCase().includes(query.toLowerCase()));

  return (
    <div className="app">
      <nav className="navbar">
        <span className="logo">Acme</span>
        <input placeholder="Search" value={query} onChange={(e) => setQuery(e.target.value)} />
      </nav>
      <ul className="menu">
        {visible.map((item) => (
          <li key={item}>{item}</li>
        ))}
      </ul>
    </div>
  );
}
