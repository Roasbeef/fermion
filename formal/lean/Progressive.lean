import Std.Tactic

namespace Fermion

structure Parts where
  high : Nat
  d1 : Nat
  d2 : Nat
  d3 : Nat
  deriving DecidableEq

-- Dividing repeatedly by the radix exposes the digits from least to most
-- significant. The representation transmits the high part and d1 first.
def split (value : Nat) : Parts :=
  ⟨value / 16 / 16 / 16, value / 16 / 16 % 16, value / 16 % 16, value % 16⟩

def join (parts : Parts) : Nat :=
  ((parts.high * 16 + parts.d1) * 16 + parts.d2) * 16 + parts.d3

theorem join_split (value : Nat) : join (split value) = value := by
  simp only [join, split]
  have low := Nat.mod_add_div value 16
  have middle := Nat.mod_add_div (value / 16) 16
  have upper := Nat.mod_add_div (value / 16 / 16) 16
  omega

theorem split_join (parts : Parts)
    (h1 : parts.d1 < 16) (h2 : parts.d2 < 16) (h3 : parts.d3 < 16) :
    split (join parts) = parts := by
  cases parts with
  | mk high d1 d2 d3 =>
    change d1 < 16 at h1
    change d2 < 16 at h2
    change d3 < 16 at h3
    have peel (q d : Nat) (bound : d < 16) : (q * 16 + d) / 16 = q := by
      omega
    have digit (q d : Nat) (bound : d < 16) : (q * 16 + d) % 16 = d := by
      omega
    unfold join split
    simp only [peel _ _ h3, peel _ _ h2, peel _ _ h1,
      digit _ _ h3, digit _ _ h2, digit _ _ h1]

theorem split_digits_bounded (value : Nat) :
    (split value).d1 < 16 ∧ (split value).d2 < 16 ∧ (split value).d3 < 16 := by
  simp only [split]
  omega

def reassemble : List Nat → List Nat → List Nat → List Nat → Option (List Nat)
  | [], [], [], [] => some []
  | high :: highs, d1 :: first, d2 :: second, d3 :: third =>
    (reassemble highs first second third).map (join ⟨high, d1, d2, d3⟩ :: ·)
  | _, _, _, _ => none

-- List equality preserves original position and each occurrence of a duplicate.
theorem reassemble_streams (values : List Nat) :
    reassemble (values.map (fun value => (split value).high)) (values.map (fun value => (split value).d1))
      (values.map (fun value => (split value).d2)) (values.map (fun value => (split value).d3)) = some values := by
  induction values with
  | nil => rfl
  | cons value rest inductionHypothesis =>
    simp only [List.map_cons, reassemble, inductionHypothesis, Option.map_some]
    change some (join (split value) :: rest) = some (value :: rest)
    rw [join_split]

inductive Stage where
  | coarse | first | second | full

def stagePrefix (stage : Stage) (value : Nat) : Nat :=
  match stage with
  | .coarse => value / 16 / 16 / 16
  | .first => value / 16 / 16
  | .second => value / 16
  | .full => value

def assembledPrefix (stage : Stage) (parts : Parts) : Nat :=
  match stage with
  | .coarse => parts.high
  | .first => parts.high * 16 + parts.d1
  | .second => (parts.high * 16 + parts.d1) * 16 + parts.d2
  | .full => join parts

theorem assembledPrefix_split (stage : Stage) (value : Nat) :
    assembledPrefix stage (split value) = stagePrefix stage value := by
  have middle := Nat.mod_add_div (value / 16) 16
  have upper := Nat.mod_add_div (value / 16 / 16) 16
  cases stage
  · rfl
  · simp only [assembledPrefix, stagePrefix, split]
    omega
  · simp only [assembledPrefix, stagePrefix, split]
    omega
  · exact join_split value

-- This structural property applies to a projection of the original mapped list.
-- A list supplied by an untrusted peer still needs authentication.
theorem absent_prefix_implies_absent_value (stage : Stage) (value : Nat)
    (values : List Nat) (absent : stagePrefix stage value ∉ values.map (stagePrefix stage)) :
    value ∉ values := by
  intro member
  exact absent (List.mem_map.mpr ⟨value, member, rfl⟩)

end Fermion
