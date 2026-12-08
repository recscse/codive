package com.acme.shop.order;

import java.util.List;
import org.springframework.data.jpa.repository.JpaRepository;
import org.springframework.data.jpa.repository.Modifying;
import org.springframework.data.jpa.repository.Query;

public interface OrderRepository extends JpaRepository<Order, Long> {

    List<Order> findByCustomerEmail(String email);

    @Query("select o from Order o join o.items i where o.status = :status")
    List<Order> findWithItemsByStatus(OrderStatus status);

    @Modifying
    @Query(value = "DELETE FROM orders WHERE status = 'CANCELLED'", nativeQuery = true)
    int purgeCancelled();
}
