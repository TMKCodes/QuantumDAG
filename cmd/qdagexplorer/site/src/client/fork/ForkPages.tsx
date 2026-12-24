import { Location, Route, Routes } from "react-router";
import { Create } from "./Create";
import { ForkPage } from "./ForkPage";
import { Start } from "./Start";

/** The pages that make a fork of QuantumDAG. They need the packager and not the explorer's backend. */
export const ForkPages = ({ location }: { location: Location }) => (
  <div className="forking">
    <Routes location={location}>
      <Route path="/create" element={<Start />} />
      <Route path="/create/:step" element={<Create />} />
      <Route path="/fork" element={<ForkPage />} />
    </Routes>
  </div>
);
