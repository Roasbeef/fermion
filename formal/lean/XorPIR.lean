import Std.Tactic

namespace Fermion.PIR

abbrev Selector (rows : Nat) := Fin rows → Bool
abbrev Row (width : Nat) := Fin width → Bool
abbrev Table (rows width : Nat) := Fin rows → Row width

def xorMasks {rows : Nat} (left right : Selector rows) : Selector rows :=
  fun index => Bool.xor (left index) (right index)

def unit {rows : Nat} (target : Fin rows) : Selector rows :=
  fun index => decide (index = target)

-- The first replica receives the mask itself. The second receives its
-- translation by the selector that singles out the requested row.
def secondSelector {rows : Nat} (target : Fin rows) (mask : Selector rows) : Selector rows :=
  xorMasks mask (unit target)

private def tail {rows : Nat} (vector : Selector (rows + 1)) : Selector rows :=
  fun index => vector index.succ

-- Evaluating one output bit folds XOR over all rows, contributing the
-- table bit exactly when the corresponding selector bit is set.
def answerBit : {rows : Nat} → Selector rows → Selector rows → Bool
  | 0, _, _ => false
  | rows + 1, selector, column =>
    Bool.xor (selector 0 && column 0) (@answerBit rows (tail selector) (tail column))

private theorem xor_and (a b c : Bool) :
    (Bool.xor a b && c) = Bool.xor (a && c) (b && c) := by
  cases a <;> cases b <;> cases c <;> rfl

private theorem xor_shuffle (a b c d : Bool) :
    Bool.xor (Bool.xor a b) (Bool.xor c d) = Bool.xor (Bool.xor a c) (Bool.xor b d) := by
  cases a <;> cases b <;> cases c <;> cases d <;> rfl

theorem answerBit_xor {rows : Nat} (left right column : Selector rows) :
    answerBit (xorMasks left right) column =
      Bool.xor (answerBit left column) (answerBit right column) := by
  induction rows with
  | zero => rfl
  | succ rows inductionHypothesis =>
    change Bool.xor (Bool.xor (left 0) (right 0) && column 0)
        (answerBit (xorMasks (tail left) (tail right)) (tail column)) =
      Bool.xor (Bool.xor (left 0 && column 0) (answerBit (tail left) (tail column)))
        (Bool.xor (right 0 && column 0) (answerBit (tail right) (tail column)))
    rw [inductionHypothesis, xor_and, xor_shuffle]

private theorem answerBit_zero {rows : Nat} (column : Selector rows) :
    answerBit (fun _ => false) column = false := by
  induction rows with
  | zero => rfl
  | succ rows inductionHypothesis =>
    change Bool.xor (false && column 0) (answerBit (fun _ => false) (tail column)) = false
    rw [inductionHypothesis]
    rfl

theorem answerBit_unit {rows : Nat} (target : Fin rows) (column : Selector rows) :
    answerBit (unit target) column = column target := by
  induction rows with
  | zero => exact Fin.elim0 target
  | succ rows inductionHypothesis =>
    refine Fin.cases ?_ ?_ target
    · have restZero : tail (unit (0 : Fin (rows + 1))) = fun _ => false := by
        funext index
        simp [tail, unit, Fin.succ_ne_zero]
      simp only [answerBit, restZero, answerBit_zero]
      simp [unit]
    · intro next
      have restUnit : tail (unit next.succ) = unit next := by
        funext index
        simp [tail, unit]
      simp only [answerBit, restUnit, inductionHypothesis]
      simp [unit, tail, Ne.symm (Fin.succ_ne_zero next)]

def answer {rows width : Nat} (table : Table rows width) (selector : Selector rows) :
    Row width :=
  fun bit => answerBit selector (fun index => table index bit)

def combine {width : Nat} (left right : Row width) : Row width :=
  fun bit => Bool.xor (left bit) (right bit)

-- Combining the selectors themselves also exposes the target's unit mask.
theorem selectors_reveal_unit {rows : Nat} (target : Fin rows) (mask : Selector rows) :
    xorMasks mask (secondSelector target mask) = unit target := by
  funext index
  unfold secondSelector xorMasks
  cases mask index <;> cases unit target index <;> rfl

-- Both replicas must answer against the same table for this equality.
theorem recover_row {rows width : Nat} (table : Table rows width)
    (target : Fin rows) (mask : Selector rows) :
    combine (answer table mask) (answer table (secondSelector target mask)) =
      table target := by
  funext bit
  unfold combine answer
  rw [← answerBit_xor, selectors_reveal_unit, answerBit_unit]

theorem secondSelector_twice {rows : Nat} (target : Fin rows) (mask : Selector rows) :
    secondSelector target (secondSelector target mask) = mask := by
  funext index
  unfold secondSelector xorMasks
  cases mask index <;> cases unit target index <;> rfl

-- A uniform finite mask stays uniform after a bijection. This is the
-- combinatorial property needed for the second replica's view.
theorem secondSelector_bijective {rows : Nat} (target : Fin rows) :
    (∀ left right : Selector rows,
      secondSelector target left = secondSelector target right → left = right) ∧
    (∀ view : Selector rows, ∃ mask, secondSelector target mask = view) := by
  constructor
  · intro left right equalView
    have translated := congrArg (secondSelector target) equalView
    simpa only [secondSelector_twice] using translated
  · intro view
    exact ⟨secondSelector target view, secondSelector_twice target view⟩

end Fermion.PIR
